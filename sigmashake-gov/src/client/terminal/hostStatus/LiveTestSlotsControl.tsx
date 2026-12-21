import {useEffect, useId, useRef, useState, type ReactElement} from 'react';
import {csrfHeaders} from '../../lib/csrf';
import {fetchApiResult, type ApiResult} from '../apiResult';
import {describeFailure} from '../autoAccept';
import {NA} from './format';
import {isRecord} from './parseUtil';

export const LIVE_TEST_SLOTS_URL = '/api/terminal/live-test-slots';
export const LIVE_TEST_SLOTS_HINT = 'Slots above 2 still need the gate memory checks.';
export const SVC_TEST_SLOTS_URL = '/api/terminal/svc-test-slots';
export const SVC_TEST_SLOTS_HINT =
  'Each service holds at most this number of test slots. The gate memory checks still apply.';
const REQUEST_TIMEOUT_MS = 10_000;
const UNREACHABLE = 'Could not reach the host.';

export interface LiveTestSlots {
  slots: number;
  source: 'file' | 'default';
  min: number;
  max: number;
}

export type LiveTestSlotsOutcome = {ok: true; value: LiveTestSlots} | {ok: false; message: string};

function isInt(v: unknown): v is number {
  return typeof v === 'number' && Number.isInteger(v);
}

export function parseLiveTestSlots(v: unknown): LiveTestSlots | null {
  if (!isRecord(v)) return null;
  const {slots, source, min, max} = v;
  if (!isInt(slots) || !isInt(min) || !isInt(max)) return null;
  if (source !== 'file' && source !== 'default') return null;
  return {slots, source, min, max};
}

function failureText(result: ApiResult<unknown>): string {
  if (result.kind === 'http' && result.message !== undefined && result.message !== '') {
    return result.message;
  }
  return describeFailure(result) || 'request failed';
}

function outcomeOf(result: ApiResult<Record<string, unknown>>): LiveTestSlotsOutcome {
  if (result.kind === 'success') {
    const value = parseLiveTestSlots(result.data);
    if (value !== null) return {ok: true, value};
    return {ok: false, message: 'The host sent an unexpected reply.'};
  }
  return {ok: false, message: failureText(result)};
}

function settle(pending: Promise<LiveTestSlotsOutcome>): Promise<LiveTestSlotsOutcome> {
  return pending.catch((): LiveTestSlotsOutcome => ({ok: false, message: UNREACHABLE}));
}

function fetchSlots(url: string, signal: AbortSignal): Promise<LiveTestSlotsOutcome> {
  return settle(
    fetchApiResult<Record<string, unknown>>(
      url,
      {headers: {...csrfHeaders()}, signal},
      isRecord,
    ).then(outcomeOf),
  );
}

function saveSlots(url: string, slots: number): Promise<LiveTestSlotsOutcome> {
  return settle(
    fetchApiResult<Record<string, unknown>>(
      url,
      {
        method: 'PUT',
        headers: {'Content-Type': 'application/json', ...csrfHeaders()},
        body: JSON.stringify({slots}),
        signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
      },
      isRecord,
    ).then(outcomeOf),
  );
}

interface SlotsApi {
  load: (signal: AbortSignal) => Promise<LiveTestSlotsOutcome>;
  save: (slots: number) => Promise<LiveTestSlotsOutcome>;
}

const LIVE_SLOTS_API: SlotsApi = {
  load: signal => fetchSlots(LIVE_TEST_SLOTS_URL, signal),
  save: slots => saveSlots(LIVE_TEST_SLOTS_URL, slots),
};

const SVC_SLOTS_API: SlotsApi = {
  load: signal => fetchSlots(SVC_TEST_SLOTS_URL, signal),
  save: slots => saveSlots(SVC_TEST_SLOTS_URL, slots),
};

function stepTarget(data: LiveTestSlots | null, busy: boolean, delta: 1 | -1): number | null {
  if (data === null || busy) return null;
  const next = data.slots + delta;
  return next >= data.min && next <= data.max ? next : null;
}

function applyOutcome(
  out: LiveTestSlotsOutcome,
  onValue: (value: LiveTestSlots) => void,
  onError: (message: string) => void,
): void {
  if (out.ok) onValue(out.value);
  else onError(out.message);
}

function slotsText(data: LiveTestSlots | null, error: string | null): string {
  if (data !== null) return String(data.slots);
  return error === null ? '…' : NA;
}

interface SlotsControlProps {
  api: SlotsApi;
  label: string;
  hint: string;
}

function SlotsControl({api, label, hint}: SlotsControlProps): ReactElement {
  const titleId = useId();
  const name = label.toLowerCase();
  const valueTestId = `${name.replace(/ /g, '-')}-value`;
  const [data, setData] = useState<LiveTestSlots | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inFlight = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    void api.load(controller.signal).then(out => {
      if (!controller.signal.aborted) applyOutcome(out, setData, setError);
    });
    return () => controller.abort();
  }, [api]);

  const save = (next: number | null): void => {
    if (next === null || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    void api.save(next).then(out => {
      inFlight.current = false;
      applyOutcome(out, setData, setError);
      setBusy(false);
    });
  };

  const fewerTo = stepTarget(data, busy, -1);
  const moreTo = stepTarget(data, busy, 1);
  const value = slotsText(data, error);

  return (
    <div className="hs-field" role="group" aria-labelledby={titleId}>
      <span id={titleId}>{label}</span>{' '}
      <button
        type="button"
        className="hs-action"
        aria-label={`Fewer ${name}`}
        disabled={fewerTo === null}
        onClick={() => save(fewerTo)}
      >
        −
      </button>{' '}
      <span aria-live="polite" data-testid={valueTestId}>
        {value}
      </span>{' '}
      <button
        type="button"
        className="hs-action"
        aria-label={`More ${name}`}
        disabled={moreTo === null}
        onClick={() => save(moreTo)}
      >
        +
      </button>
      {error === null ? null : (
        <p className="hs-error" role="alert">
          {error}
        </p>
      )}
      <p className="hs-note">{hint}</p>
    </div>
  );
}

export function LiveTestSlotsControl(): ReactElement {
  return (
    <>
      <SlotsControl api={LIVE_SLOTS_API} label="Live test slots" hint={LIVE_TEST_SLOTS_HINT} />
      <SlotsControl api={SVC_SLOTS_API} label="Holds per service" hint={SVC_TEST_SLOTS_HINT} />
    </>
  );
}
