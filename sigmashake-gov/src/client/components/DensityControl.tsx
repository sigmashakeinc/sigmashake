import { DENSITY_OPTIONS, resolveDensityId, useDensity } from "../hooks/useDensity";
import { Select } from "./ui/field";

export function DensityControl() {
	const { density, setDensity } = useDensity();
	return (
		<Select
			controlSize="sm"
			value={density}
			onChange={(e) => setDensity(resolveDensityId(e.target.value))}
			aria-label="Density"
			title="Density"
			className="min-w-[90px]"
		>
			{DENSITY_OPTIONS.map((opt) => (
				<option key={opt.value} value={opt.value}>
					{opt.label}
				</option>
			))}
		</Select>
	);
}
