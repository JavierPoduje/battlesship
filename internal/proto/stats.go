package proto

// The public record, served over REST (/api/v1/top, /players, /games) and
// rendered by both clients. These are documents, not socket messages.

// LeaderRow is one line of a leaderboard.
type LeaderRow struct {
	Rank   int    `json:"rank"`
	Handle string `json:"handle"`
	Rating int    `json:"rating"`
	RD     int    `json:"rd"`
	Games  int    `json:"games"`
	Wins   int    `json:"wins"`
	Losses int    `json:"losses"`
}

// Leaderboard lists a pool's established players (RD < 110, 10+ games).
type Leaderboard struct {
	Pool string      `json:"pool" ts:"Mode"`
	Rows []LeaderRow `json:"rows"`
}

// RatingPoint is a rating after a game, at Unix ms.
type RatingPoint struct {
	At     int64 `json:"at"`
	Rating int   `json:"rating"`
}

// PoolStats is a player's standing in one pool.
type PoolStats struct {
	Pool        string        `json:"pool" ts:"Mode"`
	Rating      int           `json:"rating"`
	RD          int           `json:"rd"`
	Provisional bool          `json:"provisional"`
	Rank        int           `json:"rank,omitempty"` // 0: not on the leaderboard
	Games       int           `json:"games"`
	Wins        int           `json:"wins"`
	Losses      int           `json:"losses"`
	History     []RatingPoint `json:"history"`
}

// GameLine is one finished game in a player's list, from their side.
type GameLine struct {
	ID       string `json:"id"`
	Pool     string `json:"pool" ts:"Mode"`
	Rated    bool   `json:"rated"`
	Opponent string `json:"opponent"`
	Result   string `json:"result" ts:"\"win\" | \"loss\" | \"none\""`
	Reason   string `json:"reason" ts:"EndReason"`
	Delta    int    `json:"delta"`
	Shots    int    `json:"shots"`
	At       int64  `json:"at"`
}

// Profile is a player's public page. Shot statistics cover their latest
// games (ProfileGames); heatmaps are 100 counts, row by row from A1.
type Profile struct {
	Handle     string      `json:"handle"`
	Since      int64       `json:"since"`
	Pools      []PoolStats `json:"pools"`
	Games      int         `json:"games"`      // games the statistics below cover
	Accuracy   int         `json:"accuracy"`   // hits per 100 shots
	ShotsToWin float64     `json:"shotsToWin"` // mean shots fired in games won by sinking; 0 if none
	FirstShots []int       `json:"firstShots"`
	Placement  []int       `json:"placement"`
	Recent     []GameLine  `json:"recent"`
}

// ProfileGames is how many recent games a profile's statistics cover.
const ProfileGames = 200

// ReplayVolley is one turn: who fired, when (Unix ms), and what happened.
type ReplayVolley struct {
	Player int    `json:"player"`
	At     int64  `json:"at"`
	Shots  []Shot `json:"shots"`
}

// Replay is a finished game, both fleets revealed.
type Replay struct {
	Match   string         `json:"match"`
	Mode    string         `json:"mode" ts:"Mode"`
	TC      string         `json:"tc" ts:"TimeControl"`
	Rated   bool           `json:"rated"`
	Seats   [2]Seat        `json:"seats"`
	Started int64          `json:"started"`
	Result  Result         `json:"result"`
	Volleys []ReplayVolley `json:"volleys"`
}

// Status is the public health page: what is running and how busy it is.
type Status struct {
	Version  string   `json:"version"`
	Up       int64    `json:"up"` // seconds since the process started
	Database bool     `json:"database"`
	Players  Presence `json:"players"`
}

// Documents are the REST types cmd/gen emits for the web next to the
// socket messages.
var Documents = []any{Leaderboard{}, Profile{}, Replay{}, Status{}}
