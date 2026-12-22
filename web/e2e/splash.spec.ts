import { expect, test } from "@playwright/test";

test("splash shows the brand, the exhibition, the live list and the ssh command", async ({ page }) => {
	const errors: string[] = [];
	page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
	page.on("pageerror", (e) => errors.push(e.message));

	await page.goto("/");
	await expect(page.getByRole("heading", { level: 1 })).toContainText("battlesship");
	// The hero is the exhibition, Kraken vs Sonar, shaded with Kraken's odds.
	const show = page.getByRole("region", { name: /exhibition/i });
	await expect(show).toBeVisible({ timeout: 10_000 });
	await expect(show.locator("td[style]").first()).toBeAttached({ timeout: 30_000 });
	await expect(page.getByRole("region", { name: "Playing now", exact: true })).toContainText("kraken");
	await expect(page.getByRole("region", { name: "Just finished", exact: true })).toBeVisible();
	await expect(page.getByRole("button", { name: /ssh battlesship\.com/ })).toBeVisible();

	// Fonts are self-hosted and must actually load (a CSP or path mistake
	// would silently fall back to a system font and break the grid).
	const loaded = await page.evaluate(async () => {
		await document.fonts.ready;
		return ["JetBrains Mono"].map((f) => document.fonts.check(`16px "${f}"`));
	});
	expect(loaded).toEqual([true]);

	await page.screenshot({ path: `test-results/splash-${test.info().project.name}.png`, fullPage: true });
	expect(errors).toEqual([]);
});

test("client routes fall back to the app, unknown assets 404", async ({ request }) => {
	expect((await request.get("/leaderboard")).status()).toBe(200);
	expect((await request.get("/assets/nope.js")).status()).toBe(404);
});

test("the status page shows the version and the database", async ({ page }) => {
	await page.goto("/");
	await page.getByRole("link", { name: "status" }).click();
	await expect(page.getByRole("status")).toBeVisible();
	await expect(page.getByRole("row", { name: /version/ })).toContainText("dev");
	await expect(page.getByRole("row", { name: /database/ })).toContainText("ok");
});

test("the footer leads to the rules", async ({ page }) => {
	await page.goto("/");
	await page.getByRole("link", { name: "How to play" }).click();
	await expect(page).toHaveURL(/\/rules$/);
	await expect(page.getByText("Sink all five enemy ships first.")).toBeVisible();
	await expect(page.getByText("A hit does not earn another shot.")).toBeVisible();
});
