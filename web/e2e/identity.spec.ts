import { execFile } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { createServer, type Server } from "node:http";
import { promisify } from "node:util";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";
import { githubPort, sshPort } from "../playwright.config";

const run = promisify(execFile);

/** Drives the real terminal client (cmd/sshplay) with a key file. */
async function terminal(...args: string[]): Promise<string> {
	try {
		const { stdout } = await run("go", ["run", "./cmd/sshplay", "-addr", `127.0.0.1:${sshPort}`, ...args], {
			cwd: "..",
			timeout: 60_000,
		});
		return stdout.trim();
	} catch (e) {
		const err = e as { stdout?: string; stderr?: string };
		return `${err.stdout ?? ""}${err.stderr ?? ""}`.trim();
	}
}

async function axe(page: Page) {
	const { violations } = await new AxeBuilder({ page }).analyze();
	expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(", ")}`)).toEqual([]);
}

const codeOf = async (page: Page) => {
	const text = await page.getByText(/ssh battlesship\.com login [A-Z0-9]{3}-[A-Z0-9]{3}/).textContent();
	return text?.match(/login (\S+)/)?.[1] ?? "";
};

// Desktop only: these share one server-side store, and one pass is the point.
test.beforeEach(() => test.skip(test.info().project.name !== "desktop", "identity runs once"));

test("terminal and browser: claim, sign in both ways, add a key, revoke, export, delete", async ({
	page,
	browser,
}) => {
	test.setTimeout(180_000);
	const k1 = test.info().outputPath("k1");
	const k2 = test.info().outputPath("k2");
	const name = `e2e${Date.now() % 1_000_000}`;

	// SSH, unknown key → claim a callsign.
	expect(await terminal("-key", k1, "-claim", name)).toBe("claimed");

	// Sign in with your terminal (web → SSH).
	await page.goto("/signin");
	await axe(page);
	const code = await codeOf(page);
	expect(await terminal("-key", k1, "-login", code)).toContain(`Signed in as ${name}`);
	await expect(page).toHaveURL(/\/play$/, { timeout: 15_000 });
	await expect(page.getByRole("link", { name })).toBeVisible();
	await expect(page.getByRole("button", { name: "Ranked" })).toBeEnabled({ timeout: 10_000 });
	expect(await terminal("-key", k1, "-login", code)).toContain("expired or was already used");

	// Extra keys: a signed-in browser adds a second machine's key.
	await page.goto("/account");
	await page.getByRole("button", { name: "add a key from another machine" }).click();
	expect(await terminal("-key", k2, "-login", await codeOf(page))).toContain(`now signs in as ${name}`);
	await page.reload();
	await expect(page.getByRole("region", { name: "SSH KEYS", exact: true }).getByRole("listitem")).toHaveCount(
		2,
	);
	await axe(page);

	// Open in browser (SSH → web), from the second key, on a "phone".
	const link = await terminal("-key", k2, "-open");
	expect(link).toMatch(/\/link\/[A-Z0-9]{3}-[A-Z0-9]{3}$/);
	const phone = await browser.newPage();
	await phone.goto(link);
	await phone.getByRole("button", { name: `Sign in as ${name}` }).click();
	await expect(phone).toHaveURL(/\/play$/);
	await expect(phone.getByRole("link", { name })).toBeVisible();

	// Sessions: two browsers; sign the phone out from here.
	await page.reload();
	const sessions = page.getByRole("region", { name: "SIGNED-IN BROWSERS", exact: true });
	await expect(sessions.getByRole("listitem")).toHaveCount(2);
	await sessions.getByRole("button", { name: "sign out" }).first().click();
	await expect(sessions.getByRole("listitem")).toHaveCount(1);
	await phone.goto("/account");
	await expect(phone.getByText("You are not signed in.")).toBeVisible();

	// The public profile of a captain with no games yet.
	await page.goto(`/u/${name}`);
	await expect(page.getByRole("heading", { name: name.toUpperCase() })).toBeVisible();
	await expect(page.getByText("No finished games yet.")).toBeVisible();
	await axe(page);
	await page.goto("/account");

	// Export.
	const download = page.waitForEvent("download");
	await page.getByRole("link", { name: /Download everything/ }).click();
	const file = await (await download).path();
	const data = JSON.parse(await import("node:fs/promises").then((fs) => fs.readFile(file, "utf8")));
	expect(data.account.handle).toBe(name);
	expect(data.sshKeys).toHaveLength(2);

	// Delete: the callsign is freed and the keys are guests again.
	await page.getByLabel(/type your callsign/).fill(name);
	await page.getByRole("button", { name: "delete account" }).click();
	await expect(page).toHaveURL(/\/$/);
	await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
	expect(await terminal("-key", k1, "-open")).toContain("never saw"); // a guest has no "open in browser"
	expect(await terminal("-key", test.info().outputPath("k3"), "-claim", name)).toBe("claimed");
});

test("sign in with GitHub, then link its SSH keys", async ({ page }) => {
	// A fake GitHub: authorize bounces straight back; the user's one key is
	// a fresh ed25519 key in authorized_keys form.
	const login = `octo${Date.now() % 1_000_000}`;
	const jwk = generateKeyPairSync("ed25519").publicKey.export({ format: "jwk" });
	const raw = Buffer.from(jwk.x ?? "", "base64url");
	const field = (b: Buffer) => Buffer.concat([Buffer.from([0, 0, 0, b.length]), b]);
	const keyLine = `ssh-ed25519 ${Buffer.concat([field(Buffer.from("ssh-ed25519")), field(raw)]).toString("base64")}`;
	const server: Server = createServer((req, res) => {
		const u = new URL(req.url ?? "/", "http://x");
		if (u.pathname === "/authorize") {
			res.writeHead(302, {
				Location: `${u.searchParams.get("redirect_uri")}?code=ok&state=${u.searchParams.get("state")}`,
			});
			return res.end();
		}
		if (u.pathname === "/token") return res.end(JSON.stringify({ access_token: "t" }));
		if (u.pathname === "/user") return res.end(JSON.stringify({ id: Date.now() % 1e9, login }));
		if (u.pathname === `/${login}.keys`) return res.end(`${keyLine}\n`);
		res.writeHead(404).end();
	});
	await new Promise<void>((ok) => server.listen(githubPort, "127.0.0.1", ok));
	try {
		await page.goto("/signin");
		await page.getByRole("link", { name: "Continue with GitHub" }).click();
		await expect(page).toHaveURL(/\/account\?keys=offer/);
		await expect(page.getByRole("region", { name: "CALLSIGN", exact: true })).toContainText(login);
		const offer = page.getByRole("region", { name: "FROM GITHUB", exact: true });
		await expect(offer).toContainText("Link this SSH key?");
		await offer.getByRole("button", { name: "link it" }).click();
		await expect(
			page.getByRole("region", { name: "SSH KEYS", exact: true }).getByRole("listitem"),
		).toHaveCount(1);
		await expect(page.getByRole("region", { name: "GITHUB", exact: true })).toContainText("Linked");
		await page.getByRole("button", { name: "sign out everywhere" }).click();
		await expect(page).toHaveURL(/\/$/);
	} finally {
		server.close();
	}
});
