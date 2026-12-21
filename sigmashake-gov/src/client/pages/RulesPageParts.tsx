import {
	InvalidRulesList,
	decodeInvalidRules,
} from "../components/InvalidRulesList";
import { RecommendedRules } from "../components/RecommendedRules";
import type { CoverageReport } from "../core/categories";

export function InvalidRulesFromData({ data }: { data: unknown }) {
	return <InvalidRulesList rules={decodeInvalidRules(data)} />;
}

export function RulesEmptyState({
	data,
	coverage,
	onChanged,
	refreshTick,
}: {
	data: unknown;
	coverage: CoverageReport;
	onChanged: () => void;
	refreshTick: number;
}) {
	return (
		<div
			className="relative space-y-4 overflow-hidden rounded-[var(--ss-radius-sm)]"
			data-tutorial="rules-recommend"
		>
			<div className="relative z-10 space-y-4">
				<InvalidRulesFromData data={data} />
				<RecommendedRules
					coverage={coverage}
					onChanged={onChanged}
					variant="empty"
					refreshTick={refreshTick}
				/>
			</div>
		</div>
	);
}
