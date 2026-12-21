import type {ProjectChipMeta} from "../projectIndicator";
import "./projectChip.css";

export function ProjectChip({
  chip,
  className = "term-project-chip",
}: {
  chip: ProjectChipMeta | null | undefined;
  className?: string;
}) {
  if (!chip) return null;
  return (
    <span
      className={className}
      role="img"
      data-level={chip.level}
      title={chip.title}
      aria-label={chip.ariaLabel}
    >
      {chip.text}
      {chip.count > 0 ? ` ⚠${chip.count}` : ""}
    </span>
  );
}
