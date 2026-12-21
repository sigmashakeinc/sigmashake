type Close = () => void;

let holder: Close | null = null;

export function claimOpenPanel(close: Close): void {
  const previous = holder;
  holder = close;
  if (previous !== null && previous !== close) previous();
}

export function releaseOpenPanel(close: Close): void {
  if (holder === close) holder = null;
}
