import { forwardRef, useEffect, useImperativeHandle, useRef } from "react";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { FitAddon } from "@xterm/addon-fit";
import { applyThemeOpacity, THEME_GHOSTTY } from "../theme";

export interface DemoXtermHandle {
  write(data: string): void;
  reset(): void;
}

export interface DemoXtermProps {
  className?: string;
  opacity?: number;
}

export const DemoXterm = forwardRef<DemoXtermHandle, DemoXtermProps>(
  function DemoXterm({ className, opacity = 0.48 }, ref) {
    const containerRef = useRef<HTMLDivElement>(null);
    const xtermRef = useRef<XTerm | null>(null);

    useEffect(() => {
      const container = containerRef.current;
      if (!container) return;

      const term = new XTerm({
        allowTransparency: true,
        theme: applyThemeOpacity(THEME_GHOSTTY, opacity),
        fontFamily: "JetBrains Mono, Cascadia Code, Fira Code, monospace",
        fontSize: 13,
        cursorBlink: false,
        disableStdin: true,
        scrollback: 200,
        convertEol: false,
      });
      const fitAddon = new FitAddon();
      term.loadAddon(fitAddon);
      term.open(container);
      xtermRef.current = term;

      const safeFit = (): void => {
        if (container.clientWidth === 0 || container.clientHeight === 0) return;
        try {
          fitAddon.fit();
        } catch {
        }
      };

      const rafId = requestAnimationFrame(safeFit);

      const observer = new ResizeObserver(safeFit);
      observer.observe(container);

      return () => {
        cancelAnimationFrame(rafId);
        observer.disconnect();
        xtermRef.current = null;
        term.dispose();
      };
      // biome-ignore lint/correctness/useExhaustiveDependencies: intentional stable mount, mirrors Terminal.tsx's own mount effect
    }, []);

    useImperativeHandle(
      ref,
      (): DemoXtermHandle => ({
        write(data: string) {
          xtermRef.current?.write(data);
        },
        reset() {
          xtermRef.current?.reset();
        },
      }),
    );

    return (
      <div
        ref={containerRef}
        className={className}
        style={{
          position: "relative",
          width: "100%",
          height: "100%",
          overflow: "hidden",
        }}
      />
    );
  },
);

DemoXterm.displayName = "DemoXterm";
