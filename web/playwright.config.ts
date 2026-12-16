import { defineConfig, devices } from "@playwright/test";

// E2E runs against the real Go binary (with the client embedded), never the
// Vite dev server: what is tested is what ships.
const port = Number(process.env.E2E_HTTP_PORT ?? 18181);
export const sshPort = Number(process.env.E2E_SSH_PORT ?? 18222);
export const githubPort = Number(process.env.E2E_GITHUB_PORT ?? 18333);
const fakeGitHub = `http://127.0.0.1:${githubPort}`;

export default defineConfig({
	testDir: "e2e",
	fullyParallel: true,
	forbidOnly: !!process.env.CI,
	retries: process.env.CI ? 1 : 0,
	reporter: process.env.CI ? [["github"], ["html", { open: "never" }]] : "list",
	use: {
		baseURL: `http://127.0.0.1:${port}`,
		trace: "retain-on-failure",
	},
	projects: [
		{ name: "desktop", use: { ...devices["Desktop Chrome"], viewport: { width: 1280, height: 800 } } },
		{ name: "mobile", use: { ...devices["Pixel 7"] } },
	],
	webServer: {
		command: `cd .. && go run ./cmd/battlesship`,
		env: {
			HTTP_ADDR: `127.0.0.1:${port}`,
			SSH_ADDR: `127.0.0.1:${sshPort}`,
			SSH_HOST_KEY_PATH: "../.data/e2e_host_key",
			PUBLIC_URL: `http://127.0.0.1:${port}`,
			// Every test browser shares one address; the limits have Go tests.
			PER_IP_LIMITS: "off",
			// GitHub sign-in against the fake in e2e/identity.spec.ts.
			GITHUB_CLIENT_ID: "e2e",
			GITHUB_CLIENT_SECRET: "e2e",
			GITHUB_AUTH_URL: `${fakeGitHub}/authorize`,
			GITHUB_TOKEN_URL: `${fakeGitHub}/token`,
			GITHUB_API_URL: fakeGitHub,
			GITHUB_KEYS_URL: fakeGitHub,
		},
		url: `http://127.0.0.1:${port}/healthz`,
		reuseExistingServer: !process.env.CI,
		timeout: 120_000,
	},
});
