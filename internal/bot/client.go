package bot

import (
	"math/rand/v2"
	"sync"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Client plays a match as a bot from the same messages a person's client
// gets, so it can know no more than they would. It answers after a short,
// human-looking pause.
type Client struct {
	bot    Bot
	clk    clock.Clock
	submit func(proto.Message)

	mu      sync.Mutex
	rng     *rand.Rand
	you     int
	phase   string
	placed  bool
	turn    int
	volley  int
	view    game.View // the opponent's board as we see it
	pending bool      // an answer is scheduled
}

// Think is the bot's pause range before each move.
var Think = [2]time.Duration{400 * time.Millisecond, 1200 * time.Millisecond}

// NewClient returns a bot client; submit delivers its moves to the server.
func NewClient(b Bot, clk clock.Clock, rng *rand.Rand, submit func(proto.Message)) *Client {
	return &Client{bot: b, clk: clk, rng: rng, submit: submit, you: -1}
}

// Name is the bot's name.
func (c *Client) Name() string { return c.bot.Name() }

// Send implements match.Client and the hub's connection.
func (c *Client) Send(env proto.Envelope) {
	m, err := proto.Decode(env)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch m := m.(type) {
	case proto.MatchSnapshot:
		c.you, c.phase, c.turn, c.volley = m.You, m.Phase, m.Turn, m.Volley
		c.placed = m.You >= 0 && m.Placed[m.You]
		c.view = game.View{}
		if m.You >= 0 {
			c.mark(m.Boards[1-m.You].Shots)
		}
	case proto.MatchEvent:
		switch m.Kind {
		case "placed":
			if m.Player == c.you {
				c.placed = true
			}
		case "battle_started":
			c.phase, c.turn, c.volley = "battle", m.Turn, m.Volley
		case "volley":
			if m.Player == c.you {
				c.mark(m.Shots)
			}
			c.turn, c.volley = m.Turn, m.Volley
		case "finished":
			c.phase = "finished"
		}
	case proto.Error:
		// A move raced a state change: look again.
	default:
		return
	}
	c.act()
}

func (c *Client) mark(shots []proto.Shot) {
	for _, s := range shots {
		cell, err := game.ParseCell(s.Cell)
		if err != nil {
			continue
		}
		c.view.Marks[cell] = game.Missed
		if s.Result != "miss" {
			c.view.Marks[cell] = game.Struck
		}
		if s.Sunk != nil {
			if ship, ok := proto.ToShip(*s.Sunk); ok {
				c.view.Sunk = append(c.view.Sunk, ship)
			}
		}
	}
}

// act schedules the bot's next move, if it has one to make. Called with mu.
func (c *Client) act() {
	if c.pending || c.you < 0 {
		return
	}
	var move func() proto.Message
	switch {
	case c.phase == "placement" && !c.placed:
		move = func() proto.Message { return proto.PlaceSubmit{Layout: proto.FromLayout(c.bot.Place(c.rng))} }
	case c.phase == "battle" && c.turn == c.you && c.volley > 0:
		move = func() proto.Message {
			v := c.view
			cells := c.bot.Fire(&v, c.volley, c.rng)
			out := proto.Fire{Cells: make([]string, len(cells))}
			for i, cell := range cells {
				out.Cells[i] = cell.String()
			}
			return out
		}
	default:
		return
	}
	c.pending = true
	pause := Think[0] + time.Duration(c.rng.Int64N(int64(Think[1]-Think[0])))
	c.clk.AfterFunc(pause, func() {
		c.mu.Lock()
		c.pending = false
		m := move()
		c.mu.Unlock()
		c.submit(m)
	})
}
