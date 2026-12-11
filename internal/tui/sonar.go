package tui

import (
	"math"

	"github.com/JavierPoduje/battlesship/internal/design"
)

// SonarLevel is how strongly a cell shows a sonar ping at a given frame:
// 0 is calm water, 4 is the crest of the ring. The web client implements the
// same function (web/src/lib/sonar.ts); both are checked against
// design/fixtures/sonar.json so the two animations stay frame-identical.
func SonarLevel(x, y, originX, originY, frame int) int {
	if frame > design.MotionPingFrames {
		return 0
	}
	// This must give bit-identical results to the TypeScript version, so it
	// uses only operations IEEE 754 rounds exactly the same way in both
	// languages. math.Hypot is out (Go and V8 use different algorithms), and
	// the explicit float64 conversion stops the compiler from fusing
	// frame*speed - dist into one FMA instruction on arm64, which rounds once
	// instead of twice. The cross-language fixture test caught a one-ulp
	// mismatch here before either was in place.
	dx, dy := float64(x-originX), float64(y-originY)
	dist := math.Sqrt(dx*dx + dy*dy)
	front := float64(float64(frame) * design.MotionRingSpeed)
	delta := front - dist
	if delta < 0 {
		return 0
	}
	band := int(delta / design.MotionRingBand)
	if band > 3 {
		return 0
	}
	return 4 - band
}
