import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// In development the Go server runs on :8080 (make dev) and Vite proxies
// everything that is not the client itself to it.
const backend = process.env.BATTLESSHIP_BACKEND ?? "http://localhost:8080";

export default defineConfig({
	plugins: [tanstackRouter({ target: "react", autoCodeSplitting: true }), react()],
	server: {
		port: 5173,
		proxy: {
			"/api": backend,
			"/healthz": backend,
			"/ws": { target: backend, ws: true },
		},
	},
	build: {
		outDir: "dist",
		emptyOutDir: true,
		sourcemap: true,
		target: "es2023",
		assetsInlineLimit: 0,
	},
	test: {
		environment: "jsdom",
		include: ["src/**/*.test.{ts,tsx}"],
	},
});
