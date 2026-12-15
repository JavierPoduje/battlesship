import { execFile } from "node:child_process";
import { promisify } from "node:util";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";
import { sshPort } from "../playwright.config";

const run = promisify(execFile);

/** Fails the test on any console error or uncaught exception. */
function watchErrors(page: Page) {
	const errors: string[] = [];
	page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
	page.on("pageerror", (e) => errors.push(e.message));
	return errors;
}

async function axe(page: Page) {
	const { violations } = await new AxeBuilder({ page }).analyze();
	expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(", ")}`)).toEqual([]);
}

const shot = (page: Page, name: string) =>
	page.screenshot({ path: `test-results/${name}-${test.info().project.name}.png`, fullPage: true });

test("a guest plays a bot in the browser, resigns, and the fleet verifies", async ({ page }) => {
	const errors = watchErrors(page);
	await page.goto("/");
	await page.getByRole("link", { name: /Play in the browser/ }).click();
	await expect(page.getByRole("button", { name: "Quick play" })).toBeFocused();
	await axe(page);
	await shot(page, "menu");

	await page.getByRole("button", { name: "Play a bot" }).click();
	await page.getByRole("button", { name: /Sonar/ }).click();
	await expect(page.getByRole("grid", { name: "YOUR WATERS" })).toBeVisible();
	await shot(page, "placement");
	await axe(page);

	// Place two ships by hand with the keyboard, then auto-place the rest.
	await page.getByRole("gridcell", { name: /^A1,/ }).focus();
	await page.keyboard.press("Enter");
	await page.keyboard.press("ArrowDown");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("gridcell", { name: /^D2, ship/ })).toBeVisible(); // A2 is under the next ghost
	await page.keyboard.press("a");

	const enemy = page.getByRole("grid", { name: "ENEMY WATERS" });
	await expect(enemy).toBeVisible({ timeout: 30_000 });
	await shot(page, "battle");
	await axe(page);
	for (const cell of ["E5", "F5"]) {
		await enemy.getByRole("gridcell", { name: new RegExp(`^${cell}, water`) }).click({ timeout: 15_000 });
		await expect(page.getByRole("grid", { name: "ENEMY WATERS" })).toBeVisible({ timeout: 15_000 });
	}
	await page.keyboard.press("r");
	await page.getByRole("button", { name: /yes, resign/ }).click();
	await expect(page.getByRole("heading", { name: "DEFEAT" })).toBeVisible();
	await expect(page.getByText("Fleet verified")).toBeVisible();
	await shot(page, "game-over");
	await axe(page);
	expect(errors).toEqual([]);
});

// The point of the whole project: one game, a browser on one side and a
// terminal on the other. The browser opens a room, a real SSH client joins
// it with `ssh … join CODE`, and both play until one fleet is sunk.
test("cross-client: a browser and a terminal play one game", async ({ page }) => {
	test.skip(test.info().project.name !== "desktop", "one cross-client game is enough");
	test.setTimeout(240_000);
	const errors = watchErrors(page);
	await page.goto("/play");
	await page.getByRole("button", { name: "Private room" }).click();
	await page.getByRole("button", { name: "Open a room" }).click();
	const command = await page.getByText(/ssh battlesship\.com join [A-Z0-9]{4}/).textContent();
	const code = command?.match(/join ([A-Z0-9]{4})/)?.[1];
	expect(code).toBeTruthy();
	await shot(page, "room");

	const terminal = run(
		"go",
		["run", "./cmd/sshplay", "-addr", `127.0.0.1:${sshPort}`, "-join", code ?? "", "-timeout", "3m"],
		{
			cwd: "..",
			timeout: 230_000,
		},
	);

	await expect(page.getByRole("grid", { name: "YOUR WATERS" })).toBeVisible({ timeout: 60_000 });
	await page.getByRole("gridcell", { name: /^A1,/ }).focus();
	await page.keyboard.press("a");

	// Fire at every cell in order; each click waits until it is our turn.
	const over = page.getByText(/replay: battlesship\.com\/g\//);
	for (let i = 0; i < 100 && !(await over.isVisible()); i++) {
		const name = `${String.fromCharCode(65 + (i % 10))}${Math.floor(i / 10) + 1}`;
		const cell = page
			.getByRole("grid", { name: "ENEMY WATERS" })
			.getByRole("gridcell", { name: new RegExp(`^${name},`) });
		await Promise.race([cell.click({ timeout: 60_000 }), over.waitFor({ timeout: 60_000 })]);
		// Wait for the shot to land before aiming the next one.
		const landed = page
			.getByRole("region", { name: /ENEMY WATERS|THEIR WATERS/ })
			.locator(`[data-cell="${i}"]`);
		await expect(landed).not.toHaveAttribute("data-tone", "water", { timeout: 60_000 });
	}
	await expect(over).toBeVisible({ timeout: 60_000 });
	const browserWon = await page.getByRole("heading", { name: "VICTORY" }).isVisible();
	const { stdout } = await terminal;
	expect(stdout.trim()).toBe(browserWon ? "defeat" : "victory");
	await expect(page.getByText("Fleet verified")).toBeVisible();
	await shot(page, "cross-client-end");
	expect(errors).toEqual([]);
});
