// Ambient types for the "desktopview" module.
// bundle-views.ts aliases the module to the desktopview-compat shim at build time.
// These types cover only the surface the setup and wizard views use.
declare module "desktopview" {
  type Req = Record<string, { params: any; response: any }>;
  type Msgs = Record<string, any>;
  type Schema = { requests: Req; messages: Msgs };
  type RPCDef = { bun: Schema; webview: Schema };

  export interface DesktopRPC<T extends RPCDef> {
    request: {
      [K in keyof T["bun"]["requests"]]: (
        params: T["bun"]["requests"][K]["params"],
      ) => Promise<T["bun"]["requests"][K]["response"]>;
    };
  }

  export class DesktopView {
    static defineRPC<T extends RPCDef>(options: {
      maxRequestTime?: number;
      handlers: {
        requests?: Record<string, unknown>;
        messages?: {
          [K in keyof T["webview"]["messages"]]?: (payload: T["webview"]["messages"][K]) => void;
        };
      };
    }): DesktopRPC<T>;
    constructor(options: { rpc: unknown });
    rpc?: DesktopRPC<any>;
  }

  const DesktopBridge: { DesktopView: typeof DesktopView };
  export default DesktopBridge;
}
