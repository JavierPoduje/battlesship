import { defineConfig, devices } from "@playwright/test";

// E2E runs against the real Go binary (with the client embedded), never the
// Vite dev server: what is tested is what ships.
const port = Number(process.env.E2E_HTTP_PORT ?? 18181);
export const sshPort = Number(process.env.E2E_SSH_PORT ?? 18222);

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
		},
		url: `http://127.0.0.1:${port}/healthz`,
		reuseExistingServer: !process.env.CI,
		timeout: 120_000,
	},
});
