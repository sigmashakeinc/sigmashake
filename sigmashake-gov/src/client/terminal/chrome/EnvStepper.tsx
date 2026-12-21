import {
  WINDOW_ENV_FIELDS,
  canStepWindowEnv,
  stepWindowEnvValue,
  withWindowEnvValue,
  type WindowEnvField,
  type WindowSessionEnv,
} from "../windowSessionEnv";

export function EnvStepperRows({
  env,
  onChange,
  idPrefix,
}: {
  env: WindowSessionEnv;
  onChange: (next: WindowSessionEnv) => void;
  idPrefix: string;
}) {
  return (
    <>
      {WINDOW_ENV_FIELDS.map((field) => (
        <EnvStepperRow
          key={field.key}
          field={field}
          value={env[field.key]}
          id={`${idPrefix}-${field.key}`}
          onChange={(value) => onChange(withWindowEnvValue(env, field.key, value))}
        />
      ))}
    </>
  );
}

function EnvStepperRow({
  field,
  value,
  id,
  onChange,
}: {
  field: WindowEnvField;
  value: number | undefined;
  id: string;
  onChange: (value: number | undefined) => void;
}) {
  const canDown = canStepWindowEnv(field, value, -1);
  const canUp = canStepWindowEnv(field, value, 1);
  const labelId = `${id}-label`;
  return (
    <div className="term-envstep-row" role="group" aria-labelledby={labelId}>
      <span className="term-envstep-label" id={labelId}>
        {field.label}
        <span className="term-sessenv-range"> ({field.min} to {field.max})</span>
      </span>
      <div className="term-envstep-controls">
        <button
          type="button"
          className="term-envstep-btn"
          aria-label={`Decrease ${field.label}`}
          disabled={!canDown}
          onClick={() => {
            if (canDown) onChange(stepWindowEnvValue(field, value, -1));
          }}
        >
          {"−"}
        </button>
        <span className="term-envstep-value" aria-live="polite" data-unset={value === undefined ? "true" : undefined}>
          {value === undefined ? "default" : String(value)}
        </span>
        <button
          type="button"
          className="term-envstep-btn"
          aria-label={`Increase ${field.label}`}
          disabled={!canUp}
          onClick={() => {
            if (canUp) onChange(stepWindowEnvValue(field, value, 1));
          }}
        >
          +
        </button>
        <button
          type="button"
          className="term-envstep-reset"
          aria-label={`Reset ${field.label}`}
          disabled={value === undefined}
          onClick={() => {
            if (value !== undefined) onChange(undefined);
          }}
        >
          Reset
        </button>
      </div>
    </div>
  );
}
