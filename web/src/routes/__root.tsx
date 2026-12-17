import { createRootRoute, Outlet } from "@tanstack/react-router";
import { ReportLink } from "../components/ReportLink";
import { copy } from "../design/tokens.gen";

export const Route = createRootRoute({
	component: Outlet,
	// A page that crashes says so and offers the report form, instead of going blank.
	errorComponent: () => (
		<main>
			<p>{copy.appCrashed}</p>
			<p>
				<ReportLink /> · <a href="/">{copy.appName}</a>
			</p>
		</main>
	),
});
