// Package proto is every message between a client (terminal, browser, bot)
// and the server: the single source of truth for both sides. cmd/gen turns
// it into web/src/proto/proto.gen.ts. See docs/protocol.md.
package proto

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/JavierPoduje/battlesship/internal/game"
)

// Version is the protocol version every envelope carries.
const Version = 1

// Envelope is the frame of every message: {"v":1,"t":"match.event","seq":41,"d":{...}}.
// Seq is set on match events (it is the event's sequence number) so a
// client can resume from the last one it saw.
type Envelope struct {
	V   int             `json:"v"`
	T   string          `json:"t"`
	Seq int64           `json:"seq,omitempty"`
	D   json.RawMessage `json:"d,omitempty"`
}

// Message is a payload. Its wire name is the "t" of its envelope.
type Message interface{ Type() string }

// ServerMessages and ClientMessages list every message by direction, in
// the order docs and generated code show them.
var (
	ServerMessages = []Message{
		Hello{},
		Pong{},
		Presence{},
		QueueStatus{},
		RoomStatus{},
		MatchSnapshot{},
		MatchEvent{},
		Error{},
		Lobby{},
		Ticker{},
	}
	ClientMessages = []Message{
		QueueJoin{},
		QueueLeave{},
		BotPlay{},
		RoomCreate{},
		RoomJoin{},
		PlaceSubmit{},
		Fire{},
		Resign{},
		Spectate{},
		Resume{},
		Ping{},
		Emote{},
	}
)

var registry = map[string]reflect.Type{}

func init() {
	for _, m := range append(append([]Message{}, ServerMessages...), ClientMessages...) {
		registry[m.Type()] = reflect.TypeOf(m)
	}
}

// Encode wraps a message in an envelope.
func Encode(seq int64, m Message) Envelope {
	d, err := json.Marshal(m)
	if err != nil {
		panic(fmt.Sprintf("proto: %T does not marshal: %v", m, err)) // our own types: a bug, not input
	}
	return Envelope{V: Version, T: m.Type(), Seq: seq, D: d}
}

// Decode errors.
var (
	ErrVersion = errors.New("proto: unsupported version")
	ErrType    = errors.New("proto: unknown message type")
)

// Decode unwraps an envelope into its message (a value, not a pointer).
func Decode(e Envelope) (Message, error) {
	if e.V != Version {
		return nil, ErrVersion
	}
	t, ok := registry[e.T]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrType, e.T)
	}
	p := reflect.New(t)
	if len(e.D) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(e.D)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(p.Interface()); err != nil {
			return nil, fmt.Errorf("proto: %s: %w", e.T, err)
		}
	}
	return p.Elem().Interface().(Message), nil
}

// ---- shared shapes ----

// Ship is a placed ship on the wire.
type Ship struct {
	Kind string `json:"kind" ts:"ShipKind"`
	Bow  string `json:"bow"`
	Dir  string `json:"dir" ts:"\"h\" | \"v\""`
}

// FromShip converts a game ship.
func FromShip(s game.Ship) Ship {
	d := "h"
	if s.Dir == game.Vertical {
		d = "v"
	}
	return Ship{Kind: s.Kind.String(), Bow: s.Bow.String(), Dir: d}
}

// FromLayout converts a game layout.
func FromLayout(l game.Layout) []Ship {
	out := make([]Ship, len(l))
	for i, s := range l {
		out[i] = FromShip(s)
	}
	return out
}

// ErrLayout is returned for a wire layout that is not a valid fleet.
var ErrLayout = errors.New("proto: bad layout")

// ToShip parses a wire ship (bounds are checked by Layout.Validate).
func ToShip(w Ship) (game.Ship, bool) {
	bow, err := game.ParseCell(w.Bow)
	if err != nil || (w.Dir != "h" && w.Dir != "v") {
		return game.Ship{}, false
	}
	for k := range game.Kind(game.NumKinds) {
		if k.String() == w.Kind {
			dir := game.Horizontal
			if w.Dir == "v" {
				dir = game.Vertical
			}
			return game.Ship{Kind: k, Bow: bow, Dir: dir}, true
		}
	}
	return game.Ship{}, false
}

// ToLayout parses and validates a wire layout (any ship order).
func ToLayout(ships []Ship) (game.Layout, error) {
	var l game.Layout
	if len(ships) != game.NumKinds {
		return l, ErrLayout
	}
	var seen [game.NumKinds]bool
	for _, w := range ships {
		s, ok := ToShip(w)
		if !ok || seen[s.Kind] {
			return l, ErrLayout
		}
		seen[s.Kind] = true
		l[s.Kind] = s
	}
	if err := l.Validate(); err != nil {
		return l, fmt.Errorf("%w: %w", ErrLayout, err)
	}
	return l, nil
}

// Identity is who a client is.
type Identity struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Guest bool   `json:"guest"`
}

// Seat is one side of a match.
type Seat struct {
	Label  string `json:"label"`
	Client string `json:"client" ts:"ClientKind"`
	Rating int    `json:"rating,omitempty"`
}

// Clock is both players' remaining time, as of ServerNow (Unix ms).
// Running is the player whose time is running, or -1.
type Clock struct {
	Left      [2]int64 `json:"left"`
	Running   int      `json:"running"`
	ServerNow int64    `json:"serverNow"`
}

// Shot is one resolved shot. Sunk is the ship it sank, revealed on sinking.
type Shot struct {
	Cell   string `json:"cell"`
	Result string `json:"result" ts:"\"miss\" | \"hit\" | \"sunk\""`
	Sunk   *Ship  `json:"sunk,omitempty"`
}

// Reveal is a fleet and its salt, sent at the end so the other side can
// check the commitment.
type Reveal struct {
	Layout []Ship `json:"layout"`
	Salt   string `json:"salt"`
}

// Result is how a match ended.
type Result struct {
	Winner int       `json:"winner"` // -1: nobody (abort)
	Reason string    `json:"reason" ts:"EndReason"`
	Rated  bool      `json:"rated"`
	Deltas [2]int    `json:"deltas"`
	Reveal [2]Reveal `json:"reveal"`
}

// ---- server → client ----

// Hello is the first message on every connection.
type Hello struct {
	You       Identity `json:"you"`
	ServerNow int64    `json:"serverNow"`
	Protocol  int      `json:"protocol"`
}

// Pong answers Ping so the client can estimate its clock offset.
type Pong struct {
	ClientNow int64 `json:"clientNow"`
	ServerNow int64 `json:"serverNow"`
}

// Presence is the live counters, sent at most every 2 s.
type Presence struct {
	Online   int `json:"online"`
	Terminal int `json:"terminal"`
	Web      int `json:"web"`
	AtSea    int `json:"atSea"`
	Queue    int `json:"queue"`
}

// QueueStatus tells a queued client how the search is going.
type QueueStatus struct {
	Mode      string `json:"mode" ts:"Mode"`
	TC        string `json:"tc" ts:"TimeControl"`
	Ranked    bool   `json:"ranked"`
	WaitingMs int64  `json:"waitingMs"`
	Window    int    `json:"window"`
	Searching bool   `json:"searching"`
}

// RoomStatus is a private room waiting for its second player.
type RoomStatus struct {
	Code string `json:"code"`
	Mode string `json:"mode" ts:"Mode"`
	TC   string `json:"tc" ts:"TimeControl"`
}

// MatchSnapshot is a match's full state as one viewer may see it. You is
// the viewer's seat, or -1 for a spectator. Own is the viewer's own fleet
// (players only); Boards[p] is player p's board as the opponent sees it.
type MatchSnapshot struct {
	Match      string    `json:"match"`
	Seq        int64     `json:"seq"`
	Mode       string    `json:"mode" ts:"Mode"`
	TC         string    `json:"tc" ts:"TimeControl"`
	Rated      bool      `json:"rated"`
	Seats      [2]Seat   `json:"seats"`
	You        int       `json:"you"`
	Controller bool      `json:"controller"`
	Phase      string    `json:"phase" ts:"Phase"`
	Placed     [2]bool   `json:"placed"`
	Own        []Ship    `json:"own,omitempty"`
	Boards     [2]Board  `json:"boards"`
	Commits    [2]string `json:"commits"`
	Turn       int       `json:"turn"`
	Volley     int       `json:"volley"`
	Clock      Clock     `json:"clock"`
	PlaceBy    int64     `json:"placeBy,omitempty"`
	Result     *Result   `json:"result,omitempty"`
	Viewers    int       `json:"viewers"`
	Exhibition bool      `json:"exhibition,omitempty"`
	Heat       []int     `json:"heat,omitempty"`
	Online     [2]bool   `json:"online"`
}

// Board is one fleet as its opponent sees it: the shots taken at it and the
// ships it has lost.
type Board struct {
	Shots []Shot `json:"shots"`
	Sunk  []Ship `json:"sunk"`
}

// MatchEvent is one change to a match. Kind says which fields are set:
//
//	placed          Player (+ Layout for that player's own clients)
//	battle_started  Commits, Turn, Volley, Clock
//	volley          Player, Shots, Turn, Volley, Clock
//	suspended       Clock (server going down; clocks frozen)
//	resumed         Clock
//	controller      Controller (this client gained or lost control)
//	presence        Online (players connected)
//	finished        Result, Clock
type MatchEvent struct {
	Match      string     `json:"match"`
	Kind       string     `json:"kind" ts:"MatchEventKind"`
	At         int64      `json:"at"`
	Player     int        `json:"player"`
	Layout     []Ship     `json:"layout,omitempty"`
	Commits    *[2]string `json:"commits,omitempty"`
	Shots      []Shot     `json:"shots,omitempty"`
	Turn       int        `json:"turn"`
	Volley     int        `json:"volley"`
	Clock      *Clock     `json:"clock,omitempty"`
	Controller *bool      `json:"controller,omitempty"`
	Online     *[2]bool   `json:"online,omitempty"`
	Result     *Result    `json:"result,omitempty"`
	Emote      string     `json:"emote,omitempty" ts:"EmoteName"`
	Heat       []int      `json:"heat,omitempty"` // spectators of Kraken: 100 cells, 0–99
}

// Error reports a rejected request. Ref is the "t" it answers.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Ref     string `json:"ref,omitempty"`
}

// ---- client → server ----

// QueueJoin enters matchmaking.
type QueueJoin struct {
	Mode   string `json:"mode" ts:"Mode"`
	TC     string `json:"tc" ts:"TimeControl"`
	Ranked bool   `json:"ranked"`
}

// BotPlay starts an unrated game against a bot right away.
type BotPlay struct {
	Mode string `json:"mode" ts:"Mode"`
	TC   string `json:"tc" ts:"TimeControl"`
	Bot  string `json:"bot" ts:"BotName"`
}

// QueueLeave leaves matchmaking.
type QueueLeave struct{}

// RoomCreate opens a private room and returns its code.
type RoomCreate struct {
	Mode string `json:"mode" ts:"Mode"`
	TC   string `json:"tc" ts:"TimeControl"`
}

// RoomJoin joins a private room by code.
type RoomJoin struct {
	Code string `json:"code"`
}

// PlaceSubmit places the fleet. An empty layout asks for auto-placement.
type PlaceSubmit struct {
	Layout []Ship `json:"layout"`
}

// Fire shoots a volley: one cell in Classic, Volley cells in Salvo.
type Fire struct {
	Cells []string `json:"cells"`
}

// Resign gives up the current match.
type Resign struct{}

// Spectate watches a match; an empty Match stops watching.
type Spectate struct {
	Match string `json:"match"`
}

// Resume reattaches to a match after a reconnect. The server replays the
// events after LastSeq, or sends a fresh snapshot if the gap is too big.
type Resume struct {
	Match   string `json:"match"`
	LastSeq int64  `json:"lastSeq"`
}

// Ping asks for a Pong.
type Ping struct {
	ClientNow int64 `json:"clientNow"`
}

// Type implementations: the wire names.

// Type implements Message.
func (Hello) Type() string { return "hello" }

// Type implements Message.
func (Pong) Type() string { return "pong" }

// Type implements Message.
func (Presence) Type() string { return "presence" }

// Type implements Message.
func (QueueStatus) Type() string { return "queue.status" }

// Type implements Message.
func (RoomStatus) Type() string { return "room.status" }

// Type implements Message.
func (MatchSnapshot) Type() string { return "match.snapshot" }

// Type implements Message.
func (MatchEvent) Type() string { return "match.event" }

// Type implements Message.
func (Error) Type() string { return "error" }

// Type implements Message.
func (QueueJoin) Type() string { return "queue.join" }

// Type implements Message.
func (QueueLeave) Type() string { return "queue.leave" }

// Type implements Message.
func (BotPlay) Type() string { return "bot.play" }

// Type implements Message.
func (RoomCreate) Type() string { return "room.create" }

// Type implements Message.
func (RoomJoin) Type() string { return "room.join" }

// Type implements Message.
func (PlaceSubmit) Type() string { return "place.submit" }

// Type implements Message.
func (Fire) Type() string { return "fire" }

// Type implements Message.
func (Resign) Type() string { return "resign" }

// Type implements Message.
func (Spectate) Type() string { return "spectate" }

// Type implements Message.
func (Emote) Type() string { return "emote" }

// Type implements Message.
func (Lobby) Type() string { return "lobby.games" }

// Type implements Message.
func (Ticker) Type() string { return "ticker" }

// Type implements Message.
func (Resume) Type() string { return "resume" }

// Type implements Message.
func (Ping) Type() string { return "ping" }

// Enums are the closed string sets the ts tags above refer to. cmd/gen emits
// them as TypeScript union types.
var Enums = []struct {
	Name   string
	Values []string
}{
	{"ShipKind", []string{"carrier", "dreadnought", "cruiser", "submarine", "destroyer"}},
	{"ClientKind", []string{"ssh", "web", "bot"}},
	{"BotName", []string{"dinghy", "sonar", "kraken"}},
	{"Mode", []string{"classic", "salvo"}},
	{"TimeControl", []string{"2+1", "5+3"}},
	{"Phase", []string{"placement", "battle", "finished"}},
	{"EndReason", []string{"sunk", "resign", "timeout", "abandon", "abort"}},
	{"MatchEventKind", []string{"placed", "battle_started", "volley", "suspended", "resumed", "controller", "presence", "finished", "emote"}},
	{"EmoteName", Emotes},
}

// Emotes are the quick messages players can send in a match.
var Emotes = []string{"gg", "glhf", "nice", "oops", "wow"}

// Emote sends a quick message to everyone in the player's match.
type Emote struct {
	Emote string `json:"emote" ts:"EmoteName"`
}

// LiveGame is a match in the live games list.
type LiveGame struct {
	Match      string  `json:"match"`
	Mode       string  `json:"mode" ts:"Mode"`
	TC         string  `json:"tc" ts:"TimeControl"`
	Rated      bool    `json:"rated"`
	Exhibition bool    `json:"exhibition,omitempty"`
	Seats      [2]Seat `json:"seats"`
	Viewers    int     `json:"viewers"`
}

// Lobby is the live games list, sent when it changes (at most every 2 s).
type Lobby struct {
	Games []LiveGame `json:"games"`
}

// TickerItem is one finished game in the results ticker. Rating is the
// winner's new rating in a rated game.
type TickerItem struct {
	Match  string `json:"match"`
	Mode   string `json:"mode" ts:"Mode"`
	Winner string `json:"winner"`
	Loser  string `json:"loser"`
	Rating int    `json:"rating,omitempty"`
	Reason string `json:"reason" ts:"EndReason"`
	Shots  int    `json:"shots"`
	At     int64  `json:"at"`
}

// Ticker carries results: the latest few on connect, then each new one.
type Ticker struct {
	Items []TickerItem `json:"items"`
}
