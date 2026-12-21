declare module "@reactbits/backgrounds/*.jsx" {
  import type { ComponentType } from "react";
  const component: ComponentType<Record<string, unknown>>;
  export default component;
}

declare module "@reactbits/backgrounds/demo-props.json" {
  const demoProps: {
    source: string;
    commit: string;
    fetched: string;
    props: Record<string, Record<string, unknown>>;
  };
  export default demoProps;
}

declare module "@reactbits/assets/*.webp" {
  const url: string;
  export default url;
}
