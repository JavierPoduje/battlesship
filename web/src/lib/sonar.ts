import { motion } from "../design/tokens.gen";

/**
 * How strongly a cell shows a sonar ping at a given frame: 0 is calm water,
 * 4 is the crest of the ring. Mirrors SonarLevel in internal/tui/sonar.go;
 * both are held to design/fixtures/sonar.json so the terminal and the browser
 * animate identically.
 */
export function sonarLevel(x: number, y: number, originX: number, originY: number, frame: number): number {
	if (frame > motion.pingFrames) return 0;
	// Math.sqrt, not Math.hypot: see the note in sonar.go on bit-identical math.
	const dx = x - originX;
	const dy = y - originY;
	const front = frame * motion.ringSpeed;
	const delta = front - Math.sqrt(dx * dx + dy * dy);
	if (delta < 0) return 0;
	const band = Math.trunc(delta / motion.ringBand);
	if (band > 3) return 0;
	return 4 - band;
}
