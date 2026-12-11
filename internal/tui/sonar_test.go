package tui

import (
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"

	"github.com/JavierPoduje/battlesship/internal/design"
)

var updateFixture = flag.Bool("update-fixture", false, "rewrite design/fixtures/sonar.json")

// sonarFixture is shared with the web client's test: both implementations
// must produce exactly these levels.
type sonarFixture struct {
	Cases []sonarCase `json:"cases"`
}

type sonarCase struct {
	OriginX int     `json:"originX"`
	OriginY int     `json:"originY"`
	Frame   int     `json:"frame"`
	Levels  [][]int `json:"levels"`
}

func computeFixture() sonarFixture {
	var f sonarFixture
	n := design.LayoutBoardSize
	for _, o := range [][2]int{{0, 0}, {4, 6}, {9, 3}} {
		for frame := 0; frame <= design.MotionPingFrames+1; frame += 3 {
			c := sonarCase{OriginX: o[0], OriginY: o[1], Frame: frame}
			for y := range n {
				row := make([]int, n)
				for x := range n {
					row[x] = SonarLevel(x, y, o[0], o[1], frame)
				}
				c.Levels = append(c.Levels, row)
			}
			f.Cases = append(f.Cases, c)
		}
	}
	return f
}

const fixturePath = "../../design/fixtures/sonar.json"

func TestSonarMatchesSharedFixture(t *testing.T) {
	got := computeFixture()
	if *updateFixture {
		b, _ := json.Marshal(got)
		if err := os.WriteFile(fixturePath, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("%v (run: go test ./internal/tui -update-fixture)", err)
	}
	var want sonarFixture
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("SonarLevel no longer matches design/fixtures/sonar.json; if intended, rerun with -update-fixture and the web test will hold the TS side to it")
	}
}

func TestSonarRingShape(t *testing.T) {
	if SonarLevel(5, 5, 5, 5, 0) != 4 {
		t.Fatal("the origin is the crest on the first frame")
	}
	if SonarLevel(9, 9, 0, 0, 1) != 0 {
		t.Fatal("a far cell is calm before the ring reaches it")
	}
	if SonarLevel(5, 5, 5, 5, design.MotionPingFrames+1) != 0 {
		t.Fatal("the sea is calm between pings")
	}
}
