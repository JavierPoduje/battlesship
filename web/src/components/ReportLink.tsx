import { copy } from "../design/tokens.gen";

/** Opens the "Report a problem" form, with the page the player was on. */
export function ReportLink() {
	const href = `/report?from=browser&page=${encodeURIComponent(location.pathname)}`;
	return (
		<a href={href} target="_blank" rel="noopener">
			{copy.appReport}
		</a>
	);
}
