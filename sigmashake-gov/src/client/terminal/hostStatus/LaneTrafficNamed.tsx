import {useMemo, type ReactElement} from 'react';
import {usePaneNames, usePaneTitles} from '../paneTitles';
import {LaneTrafficPanel} from './LaneTrafficPanel';
import {
  NO_SESSION_NAMES,
  SESSION_NAMES_POLL_MS,
  fetchSessionNames,
  mergeSessionNames,
  type SessionNames,
} from './sessionNames';
import type {SessionTrafficMap, TrafficLane} from './sessionTraffic';
import {usePolled} from './usePolled';

interface BodyProps {
  lane: TrafficLane;
  traffic: SessionTrafficMap;
}

function GivenNames(props: BodyProps & {listed: SessionNames}): ReactElement {
  const panes = usePaneTitles();
  const paneNames = usePaneNames();
  const names = useMemo(() => mergeSessionNames(panes, props.listed), [panes, props.listed]);
  return (
    <LaneTrafficPanel lane={props.lane} traffic={props.traffic} names={names} paneNames={paneNames} />
  );
}

function FetchedNames(props: BodyProps): ReactElement {
  const listed = usePolled(fetchSessionNames, SESSION_NAMES_POLL_MS);
  return <GivenNames {...props} listed={listed ?? NO_SESSION_NAMES} />;
}

export function LaneTrafficNamed(props: BodyProps & {listed: SessionNames | null}): ReactElement {
  const {listed, ...rest} = props;
  return listed === null ? <FetchedNames {...rest} /> : <GivenNames {...rest} listed={listed} />;
}
