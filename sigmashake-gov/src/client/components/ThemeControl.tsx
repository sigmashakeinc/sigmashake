import { THEME_OPTIONS, type ThemeId, useTheme } from "../hooks/useTheme";
import { Select } from "./ui/field";

export function ThemeControl() {
	const { theme, setTheme } = useTheme();
	return (
		<Select
			controlSize="sm"
			value={theme}
			onChange={(e) => setTheme(e.target.value as ThemeId)}
			aria-label="Color theme"
			title="Color theme"
			className="min-w-[90px]"
		>
			{THEME_OPTIONS.map((opt) => (
				<option key={opt.value} value={opt.value}>
					{opt.label}
				</option>
			))}
		</Select>
	);
}
