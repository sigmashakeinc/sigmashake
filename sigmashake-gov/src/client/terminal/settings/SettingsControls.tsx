import type { ReactNode } from "react";
import { type SettingId, settingLabelId } from "./settingsModel";
import "./settings.css";

export function Setting({
  id,
  label,
  hint,
  children,
}: {
  id: SettingId;
  label: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="term-set-block" data-setting={id}>
      <h3 className="ss-label" id={settingLabelId(id)}>
        {label}
      </h3>
      {children}
      {hint !== undefined && <p className="term-set-hint">{hint}</p>}
    </section>
  );
}

export function Hint({ children }: { children: ReactNode }) {
  return <p className="term-set-hint">{children}</p>;
}

export function ErrorText({ children }: { children: ReactNode }) {
  return (
    <p className="term-set-error" role="alert">
      {children}
    </p>
  );
}

export function SwitchRow({
  checked,
  disabled,
  onChange,
  children,
}: {
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
  children: ReactNode;
}) {
  return (
    <label className="term-set-switch" data-disabled={disabled === true ? "" : undefined}>
      <input
        type="checkbox"
        role="switch"
        className="ss-switch"
        checked={checked}
        disabled={disabled === true}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>{children}</span>
    </label>
  );
}

export function Segmented({
  labelledBy,
  options,
  value,
  onChange,
  labels,
}: {
  labelledBy: string;
  options: readonly string[];
  value: string;
  onChange: (next: string) => void;
  labels?: Partial<Record<string, string>>;
}) {
  return (
    <div className="ss-segmented term-set-seg" role="group" aria-labelledby={labelledBy}>
      {options.map((option) => (
        <button
          key={option}
          type="button"
          className="ss-segmented-item term-set-seg-btn"
          aria-pressed={value === option}
          onClick={() => onChange(option)}
        >
          {labels?.[option] ?? option}
        </button>
      ))}
    </div>
  );
}
