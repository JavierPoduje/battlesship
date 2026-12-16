// Package hub is where every client meets: sessions, presence, the
// matchmaking queue, private rooms, spectators, and the registry of live
// matches (restored from the store on boot). Terminal, browser and bot
// clients are all just Conns to it.
package hub

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/JavierPoduje/battlesship/internal/bot"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/rating"
)

// Each client may send MsgRate messages a second, in bursts of MsgBurst; the
// rest are refused. Play needs far less (one shot or volley per turn).
const (
	MsgRate  = 10
	MsgBurst = 30
)

// Matchmaking rules (plan Phase 2).
const (
	BaseWindow   = 50               // rating difference accepted at once
	WindowStep   = 25               // added every WindowEvery
	WindowEvery  = 5 * time.Second  //
	BotFallback  = 20 * time.Second // quick play only; never ranked
	codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	idAlphabet   = "abcdefghijkmnpqrstuvwxyz23456789"
)

// Store is what the hub needs from persistence.
type Store interface {
	match.Store
	Rating(ctx context.Context, player string, pool game.Mode) (rating.Rating, error)
	// CanRank reports whether an account is old enough for rated games.
	CanRank(ctx context.Context, player string, now time.Time) (bool, error)
	Live(ctx context.Context) ([]string, error)
	Events(ctx context.Context, id string) ([]match.Event, error)
}

// Conn is a client connection. Send must not block (a slow client's
// adapter drops or disconnects, the hub never waits).
type Conn interface {
	Send(proto.Envelope)
}

// Session is one connected client.
type Session struct {
	ID    proto.Identity
	Kind  string // ssh | web | bot
	conn  Conn
	since time.Time
	limit *rate.Limiter // nil for bots
	// spread delays this terminal's share of each broadcast, so terminals
	// redraw across the window instead of all at once (each redraw costs
	// the server real CPU; moves would queue behind a burst of them).
	spread time.Duration

	// guarded by Hub.mu
	actor  *match.Actor
	seat   int
	ticket *ticket
	room   string
}

// Send implements match.Client.
func (s *Session) Send(e proto.Envelope) { s.conn.Send(e) }

type ticket struct {
	s      *Session
	mode   game.Mode
	tc     clock.TimeControl
	ranked bool
	rating float64
	since  time.Time
}

type room struct {
	host *Session
	mode game.Mode
	tc   clock.TimeControl
}

// Options configure a hub.
type Options struct {
	Clock  clock.Clock
	Store  Store
	Logger *slog.Logger
	// Exhibition keeps a Kraken vs. Sonar game running for the home page.
	Exhibition bool
}

// spreadWindow is how far terminal broadcasts are spread; it stays under
// the two-second broadcast period so a terminal's updates keep their order.
const spreadWindow = 1500 * time.Millisecond

// ExhibitionPause is the break between exhibition games.
const ExhibitionPause = 15 * time.Second

// tickerSize is how many recent results a new client is sent.
const tickerSize = 8

// Hub is safe for concurrent use.
type Hub struct {
	opt      Options
	mu       sync.Mutex
	sessions map[*Session]bool
	actors   map[string]*match.Actor
	byPlayer map[string]string // player id → live match id
	queue    []*ticket
	rooms    map[string]*room
	rng      *rand.Rand

	exhibition     string    // the exhibition's match id, "" between games
	nextExhibition time.Time // when the next one starts
	ticker         []proto.TickerItem
	tickerNew      []proto.TickerItem // results not yet broadcast
	sentPresence   proto.Presence     // the last presence broadcast
	lobby          string             // the last games list sent, to send only changes
	finished       map[string]int     // matches finished, by end reason (for /metrics)
}

// New returns a hub.
func New(opt Options) *Hub {
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	return &Hub{
		opt: opt, sessions: map[*Session]bool{}, actors: map[string]*match.Actor{},
		byPlayer: map[string]string{}, rooms: map[string]*room{}, rng: secureRand(), finished: map[string]int{},
	}
}

// secureRand is a fast generator seeded from the OS, for salts, ids and
// codes that must not be guessable.
func secureRand() *rand.Rand {
	var seed [32]byte
	_, _ = cryptorand.Read(seed[:]) // never fails on supported platforms
	return rand.New(rand.NewChaCha8(seed))
}

// Connect registers a client, greets it, and puts it straight back into
// its live match if it has one.
func (h *Hub) Connect(id proto.Identity, kind string, conn Conn) *Session {
	s := &Session{ID: id, Kind: kind, conn: conn, seat: -1, since: h.opt.Clock.Now()}
	if kind != "bot" {
		s.limit = rate.NewLimiter(MsgRate, MsgBurst)
	}
	s.Send(proto.Encode(0, proto.Hello{You: id, ServerNow: h.opt.Clock.Now().UnixMilli(), Protocol: proto.Version}))
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[s] = true
	if kind == "ssh" {
		s.spread = time.Duration(h.rng.Int64N(int64(spreadWindow)))
	}
	if kind != "bot" {
		s.Send(proto.Encode(0, h.presenceLocked()))
		s.Send(proto.Encode(0, h.lobbyLocked()))
		s.Send(proto.Encode(0, proto.Ticker{Items: append([]proto.TickerItem{}, h.ticker...)}))
	}
	if mid, ok := h.byPlayer[id.ID]; ok {
		h.attachLocked(s, h.actors[mid], -1)
	}
	return s
}

// Disconnect forgets a client: out of the queue, its room closed, detached
// from its match (whose clock keeps running).
func (h *Hub) Disconnect(s *Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sessions, s)
	h.dequeueLocked(s)
	if s.room != "" {
		delete(h.rooms, s.room)
		s.room = ""
	}
	if s.actor != nil {
		s.actor.Detach(s)
		s.actor = nil
	}
}

// Handle processes one envelope from a client.
func (h *Hub) Handle(s *Session, env proto.Envelope) {
	if s.limit != nil && !s.limit.Allow() {
		h.fail(s, env.T, "rate_limited", "slow down")
		return
	}
	m, err := proto.Decode(env)
	if err != nil {
		h.fail(s, env.T, "bad_message", err.Error())
		return
	}
	h.handle(s, m)
}

func (h *Hub) fail(s *Session, ref, code, msg string) {
	s.Send(proto.Encode(0, proto.Error{Code: code, Message: msg, Ref: ref}))
}

func (h *Hub) handle(s *Session, m proto.Message) {
	ref := m.Type()
	switch m := m.(type) {
	case proto.Ping:
		s.Send(proto.Encode(0, proto.Pong{ClientNow: m.ClientNow, ServerNow: h.opt.Clock.Now().UnixMilli()}))
	case proto.QueueJoin:
		mode, tc, err := parseGame(m.Mode, m.TC)
		if err != nil {
			h.fail(s, ref, "invalid", err.Error())
			return
		}
		if m.Ranked && s.ID.Guest {
			h.fail(s, ref, "account_required", "ranked games keep a rating, so they need an account: create one first (press c in the terminal, or sign in on the website)")
			return
		}
		if m.Ranked {
			if ok, err := h.opt.Store.CanRank(context.Background(), s.ID.ID, h.opt.Clock.Now()); err != nil || !ok {
				h.fail(s, ref, "account_too_new", "ranked opens a day after you create your account: play quick games until then")
				return
			}
		}
		r, err := h.opt.Store.Rating(context.Background(), s.ID.ID, mode)
		if err != nil {
			h.opt.Logger.Error("rating lookup", "player", s.ID.ID, "err", err)
			r = rating.Default
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.freeLocked(s, ref) {
			return
		}
		h.dequeueLocked(s)
		t := &ticket{s: s, mode: mode, tc: tc, ranked: m.Ranked, rating: r.R, since: h.opt.Clock.Now()}
		s.ticket = t
		h.queue = append(h.queue, t)
		h.statusLocked(t)
		h.matchmakeLocked()
	case proto.BotPlay:
		mode, tc, err := parseGame(m.Mode, m.TC)
		var opp bot.Bot
		for _, b := range bot.All {
			if b.Name() == m.Bot {
				opp = b
			}
		}
		if err != nil || opp == nil {
			h.fail(s, ref, "invalid", "unknown mode, time control or bot")
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.freeLocked(s, ref) {
			return
		}
		h.dequeueLocked(s)
		h.startLocked([2]*Session{s, h.botLocked(opp)}, [2]float64{}, mode, tc, false)
	case proto.QueueLeave:
		h.mu.Lock()
		defer h.mu.Unlock()
		if t := s.ticket; t != nil {
			h.dequeueLocked(s)
			s.Send(proto.Encode(0, proto.QueueStatus{Mode: t.mode.String(), TC: t.tc.ID, Ranked: t.ranked}))
		}
		if s.room != "" { // leaving also closes a private room
			delete(h.rooms, s.room)
			s.room = ""
			s.Send(proto.Encode(0, proto.QueueStatus{}))
		}
	case proto.RoomCreate:
		mode, tc, err := parseGame(m.Mode, m.TC)
		if err != nil {
			h.fail(s, ref, "invalid", err.Error())
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.freeLocked(s, ref) {
			return
		}
		h.dequeueLocked(s)
		if s.room != "" {
			delete(h.rooms, s.room)
		}
		code := h.codeLocked()
		h.rooms[code] = &room{host: s, mode: mode, tc: tc}
		s.room = code
		s.Send(proto.Encode(0, proto.RoomStatus{Code: code, Mode: mode.String(), TC: tc.ID}))
	case proto.RoomJoin:
		h.mu.Lock()
		defer h.mu.Unlock()
		r, ok := h.rooms[normalizeCode(m.Code)]
		switch {
		case !ok:
			h.fail(s, ref, "no_room", "no room with that code")
		case r.host == s || r.host.ID.ID == s.ID.ID:
			h.fail(s, ref, "own_room", "that is your own room")
		case h.freeLocked(s, ref):
			delete(h.rooms, r.host.room)
			r.host.room = ""
			h.dequeueLocked(s)
			h.startLocked([2]*Session{r.host, s}, [2]float64{}, r.mode, r.tc, false)
		}
	case proto.PlaceSubmit:
		var l *game.Layout
		if len(m.Layout) > 0 {
			parsed, err := proto.ToLayout(m.Layout)
			if err != nil {
				h.fail(s, ref, "invalid", err.Error())
				return
			}
			l = &parsed
		}
		if a := h.actorOf(s, ref); a != nil {
			a.Place(s, l)
		}
	case proto.Fire:
		cells := make([]game.Cell, len(m.Cells))
		for i, c := range m.Cells {
			cell, err := game.ParseCell(c)
			if err != nil {
				h.fail(s, ref, "invalid", fmt.Sprintf("%q is not a cell", c))
				return
			}
			cells[i] = cell
		}
		if a := h.actorOf(s, ref); a != nil {
			a.Fire(s, cells)
		}
	case proto.Resign:
		if a := h.actorOf(s, ref); a != nil {
			a.Resign(s)
		}
	case proto.Spectate:
		if m.Match == "" {
			h.unwatch(s)
			return
		}
		h.watch(s, m.Match, -1, ref)
	case proto.Emote:
		if !slices.Contains(proto.Emotes, m.Emote) {
			h.fail(s, ref, "invalid", "unknown emote")
			return
		}
		if a := h.actorOf(s, ref); a != nil {
			a.Emote(s, m.Emote)
		}
	case proto.Resume:
		h.watch(s, m.Match, m.LastSeq, ref)
	default:
		h.fail(s, ref, "invalid", "not a client message")
	}
}

// freeLocked reports whether s may start something new; it may not while
// playing a live match.
func (h *Hub) freeLocked(s *Session, ref string) bool {
	if s.actor != nil && s.seat >= 0 {
		h.fail(s, ref, "in_match", "finish or resign your match first")
		return false
	}
	return true
}

func (h *Hub) actorOf(s *Session, ref string) *match.Actor {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.actor == nil || s.seat < 0 {
		h.fail(s, ref, "no_match", "you are not playing a match")
		return nil
	}
	return s.actor
}

// watch attaches s to a match: as its player if it is one, else as a
// spectator.
func (h *Hub) watch(s *Session, id string, lastSeq int64, ref string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	a, ok := h.actors[id]
	if !ok {
		h.fail(s, ref, "no_match", "that match is not live")
		return
	}
	if s.actor != nil && s.actor != a {
		if s.seat >= 0 {
			h.fail(s, ref, "in_match", "finish or resign your match first")
			return
		}
		s.actor.Detach(s)
	}
	h.dequeueLocked(s)
	h.attachLocked(s, a, lastSeq)
}

// unwatch stops s spectating (a player stays in their match).
func (h *Hub) unwatch(s *Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.actor != nil && s.seat < 0 {
		s.actor.Detach(s)
		s.actor = nil
	}
}

func (h *Hub) attachLocked(s *Session, a *match.Actor, lastSeq int64) {
	seat := match.Spectator
	for p, st := range a.Config().Seats {
		if st.Player == s.ID.ID {
			seat = p
		}
	}
	s.actor, s.seat = a, seat
	if seat == match.Spectator {
		s.seat = -1
	}
	a.Attach(s, seat, lastSeq)
}

func (h *Hub) dequeueLocked(s *Session) {
	if s.ticket == nil {
		return
	}
	for i, t := range h.queue {
		if t == s.ticket {
			h.queue = append(h.queue[:i], h.queue[i+1:]...)
			break
		}
	}
	s.ticket = nil
}

func window(wait time.Duration) float64 {
	return BaseWindow + WindowStep*math.Floor(float64(wait)/float64(WindowEvery))
}

func (h *Hub) statusLocked(t *ticket) {
	wait := h.opt.Clock.Now().Sub(t.since)
	t.s.Send(proto.Encode(0, proto.QueueStatus{
		Mode: t.mode.String(), TC: t.tc.ID, Ranked: t.ranked, WaitingMs: wait.Milliseconds(),
		Window: int(window(wait)), Searching: true,
	}))
}

// matchmakeLocked pairs waiting players, oldest first. Two tickets match
// when they want the same game and their rating gap fits both windows.
// Quick-play tickets that waited long enough get a bot.
func (h *Hub) matchmakeLocked() {
	now := h.opt.Clock.Now()
	for i := 0; i < len(h.queue); i++ {
		a := h.queue[i]
		for j := i + 1; j < len(h.queue); j++ {
			b := h.queue[j]
			if a.mode != b.mode || a.tc != b.tc || a.ranked != b.ranked || a.s.ID.ID == b.s.ID.ID {
				continue
			}
			gap := math.Abs(a.rating - b.rating)
			if gap <= window(now.Sub(a.since)) && gap <= window(now.Sub(b.since)) {
				h.dequeueLocked(a.s)
				h.dequeueLocked(b.s)
				h.startLocked([2]*Session{a.s, b.s}, [2]float64{a.rating, b.rating}, a.mode, a.tc, a.ranked)
				i--
				break
			}
		}
	}
	for _, t := range append([]*ticket(nil), h.queue...) {
		if !t.ranked && now.Sub(t.since) >= BotFallback {
			h.dequeueLocked(t.s)
			h.startLocked([2]*Session{t.s, h.botLocked(botFor(t.rating))}, [2]float64{}, t.mode, t.tc, false)
		}
	}
}

// botFor picks an opponent of about the player's strength.
func botFor(r float64) bot.Bot {
	switch {
	case r < 1300:
		return bot.Dinghy{}
	case r < 1700:
		return bot.Sonar{}
	}
	return bot.Kraken{}
}

func (h *Hub) botLocked(b bot.Bot) *Session {
	s := &Session{ID: proto.Identity{ID: "bot:" + b.Name(), Label: b.Name()}, Kind: "bot", seat: -1}
	s.conn = bot.NewClient(b, h.opt.Clock, rand.New(rand.NewPCG(h.rng.Uint64(), h.rng.Uint64())), func(m proto.Message) { h.handle(s, m) })
	return s
}

// startLocked creates a match between two sessions, in random seat order.
// A rated game shows the players' ratings.
func (h *Hub) startLocked(players [2]*Session, ratings [2]float64, mode game.Mode, tc clock.TimeControl, rated bool) string {
	if h.rng.IntN(2) == 1 {
		players[0], players[1] = players[1], players[0]
		ratings[0], ratings[1] = ratings[1], ratings[0]
	}
	cfg := match.Config{ID: h.idLocked(), Mode: mode, TC: tc, Rated: rated}
	for p, s := range players {
		cfg.Seats[p] = match.Seat{Player: s.ID.ID, Label: s.ID.Label, Client: s.Kind}
		if rated {
			cfg.Seats[p].Rating = int(math.Round(ratings[p]))
		}
	}
	return h.beginLocked(cfg, players)
}

// beginLocked runs a configured match and seats its players.
func (h *Hub) beginLocked(cfg match.Config, players [2]*Session) string {
	core := match.New(cfg, h.opt.Clock.Now(), rand.New(rand.NewChaCha8(seed32(h.rng))))
	h.runLocked(core, []match.Event{core.Log[0].Event})
	for _, s := range players {
		h.attachLocked(s, h.actors[cfg.ID], -1)
	}
	return cfg.ID
}

// exhibitionLocked starts the next exhibition game when it is due.
func (h *Hub) exhibitionLocked() {
	now := h.opt.Clock.Now()
	if !h.opt.Exhibition || h.exhibition != "" || now.Before(h.nextExhibition) {
		return
	}
	cfg := match.Config{ID: h.idLocked(), Mode: game.Classic, TC: clock.Rapid, Exhibition: true}
	players := [2]*Session{h.botLocked(bot.Kraken{}), h.botLocked(bot.Sonar{})}
	for p, s := range players {
		cfg.Seats[p] = match.Seat{Player: s.ID.ID, Label: s.ID.Label, Client: s.Kind}
	}
	h.exhibition = h.beginLocked(cfg, players)
}

func (h *Hub) runLocked(core *match.Core, pending []match.Event) {
	cfg := core.S.Config
	var st match.Store = h.opt.Store
	if cfg.Exhibition {
		st = nopStore{} // a game every few minutes, forever: not worth keeping
	}
	a := match.Start(core, match.Options{
		Clock: h.opt.Clock, Store: st, Logger: h.opt.Logger, Pending: pending, OnEnd: h.ended,
	})
	h.actors[cfg.ID] = a
	for _, seat := range cfg.Seats {
		if seat.Client != "bot" {
			h.byPlayer[seat.Player] = cfg.ID
		}
	}
}

func seed32(r *rand.Rand) (s [32]byte) {
	for i := 0; i < 32; i += 8 {
		binary.LittleEndian.PutUint64(s[i:], r.Uint64())
	}
	return s
}

// ended forgets a finished match. Its players are free again, and the
// result goes in the ticker.
func (h *Hub) ended(sum match.Summary) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := sum.Config.ID
	if id != h.exhibition {
		h.finished[sum.End.Reason]++
	}
	if id == h.exhibition {
		h.exhibition, h.nextExhibition = "", h.opt.Clock.Now().Add(ExhibitionPause)
	} else if item, ok := tickerItem(sum); ok {
		h.ticker = append(h.ticker, item)[max(0, len(h.ticker)+1-tickerSize):]
		h.tickerNew = append(h.tickerNew, item)[max(0, len(h.tickerNew)+1-tickerSize):]
	}
	a := h.actors[id]
	delete(h.actors, id)
	for player, mid := range h.byPlayer {
		if mid == id {
			delete(h.byPlayer, player)
		}
	}
	for s := range h.sessions {
		if s.actor == a {
			s.actor, s.seat = nil, -1
		}
	}
}

func (h *Hub) idLocked() string {
	for {
		b := make([]byte, 8)
		for i := range b {
			b[i] = idAlphabet[h.rng.IntN(len(idAlphabet))]
		}
		if _, taken := h.actors[string(b)]; !taken {
			return string(b)
		}
	}
}

func (h *Hub) codeLocked() string {
	for {
		b := make([]byte, 4)
		for i := range b {
			b[i] = codeAlphabet[h.rng.IntN(len(codeAlphabet))]
		}
		if _, taken := h.rooms[string(b)]; !taken {
			return string(b)
		}
	}
}

// normalizeCode accepts codes typed in any case.
func normalizeCode(c string) string {
	b := []byte(c)
	for i, x := range b {
		if x >= 'a' && x <= 'z' {
			b[i] = x - 32
		}
	}
	return string(b)
}

// ErrGame is returned for an unknown mode or time control.
var ErrGame = errors.New("unknown mode or time control")

func parseGame(mode, tc string) (game.Mode, clock.TimeControl, error) {
	m, ok := game.ParseMode(mode)
	if !ok {
		return 0, clock.TimeControl{}, ErrGame
	}
	for _, t := range []clock.TimeControl{clock.Blitz, clock.Rapid} {
		if t.ID == tc {
			return m, t, nil
		}
	}
	return 0, clock.TimeControl{}, ErrGame
}

// Tick runs matchmaking and tells queued players how the search is going.
// Run calls it every second.
func (h *Hub) Tick() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.exhibitionLocked()
	h.matchmakeLocked()
	for _, t := range h.queue {
		h.statusLocked(t)
	}
}

// Presence is the live counters. Bots are never counted.
func (h *Hub) Presence() proto.Presence {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.presenceLocked()
}

func (h *Hub) presenceLocked() proto.Presence {
	p := proto.Presence{AtSea: len(h.actors), Queue: len(h.queue)}
	if h.exhibition != "" {
		p.AtSea-- // the exhibition is a show, not a battle
	}
	for s := range h.sessions {
		switch s.Kind {
		case "ssh":
			p.Terminal++
		case "web":
			p.Web++
		}
	}
	p.Online = p.Terminal + p.Web
	return p
}

// Run ticks matchmaking every second and broadcasts presence every two,
// until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		h.Tick()
		if n%2 == 0 {
			h.broadcast()
		}
	}
}

// Restore brings back every match that was live when the server stopped,
// crediting the downtime to the clocks. Bot seats get fresh bot clients.
func (h *Hub) Restore(ctx context.Context) error {
	ids, err := h.opt.Store.Live(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		evs, err := h.opt.Store.Events(ctx, id)
		if err != nil {
			return err
		}
		core, fresh, err := match.Restore(evs, h.opt.Clock.Now(), rand.New(rand.NewChaCha8(seed32(h.rng))))
		if err != nil {
			h.opt.Logger.Error("restore match", "match", id, "err", err)
			continue
		}
		if core.S.Phase == match.Over {
			continue
		}
		h.runLocked(core, fresh)
		for _, seat := range core.S.Config.Seats {
			if seat.Client != "bot" {
				continue
			}
			for _, b := range bot.All {
				if "bot:"+b.Name() == seat.Player {
					h.attachLocked(h.botLocked(b), h.actors[id], -1)
				}
			}
		}
		h.opt.Logger.Info("match restored", "match", id, "seq", core.S.Seq)
	}
	return nil
}

// Shutdown freezes every live match's clocks and stores that, so Restore
// can continue them.
func (h *Hub) Shutdown() {
	h.mu.Lock()
	for s := range h.sessions {
		if s.Kind != "bot" {
			s.Send(proto.Encode(0, proto.Error{Code: "restarting", Message: "the server is restarting: back in a moment"}))
		}
	}
	actors := make([]*match.Actor, 0, len(h.actors))
	for _, a := range h.actors {
		actors = append(actors, a)
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, a := range actors {
		wg.Go(a.Suspend)
	}
	wg.Wait()
}
