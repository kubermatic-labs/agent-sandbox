import { FitAddon } from '@xterm/addon-fit';
import { WebglAddon } from '@xterm/addon-webgl';
import { Terminal as XTerm, type ITheme } from '@xterm/xterm';
import { ConfirmDialog } from '@kubermatic/ui-kit';
import { useEffect, useRef, useState } from 'react';

import { ackTerminal, message, onTerminal, openTask, resizeTerminal, writeTerminal, type Task } from './api';

// Fixed per theme, chosen to stay readable on the kit's backgrounds. The kit has no tokens for them (desktop spec 2.4).
/* eslint-disable kubermatic/no-color-literals */
const LIGHT: ITheme = {
  black: '#24292f', red: '#b3261e', green: '#1a6e35', yellow: '#7d5200', blue: '#0b57a8', magenta: '#7c3aa8', cyan: '#0f6674', white: '#57606a',
  brightBlack: '#57606a', brightRed: '#8f1d17', brightGreen: '#135427', brightYellow: '#633f00', brightBlue: '#08437f', brightMagenta: '#602a85', brightCyan: '#0b4d58', brightWhite: '#24292f',
};
const DARK: ITheme = {
  black: '#8b949e', red: '#ff8f88', green: '#7ee29a', yellow: '#f2c14e', blue: '#84c0ff', magenta: '#d8a8ff', cyan: '#76dbe8', white: '#e6edf3',
  brightBlack: '#a5aeb8', brightRed: '#ffb3ae', brightGreen: '#a7f0bb', brightYellow: '#ffd97a', brightBlue: '#aed6ff', brightMagenta: '#e8caff', brightCyan: '#a5ebf4', brightWhite: '#ffffff',
};
/* eslint-enable kubermatic/no-color-literals */

/** xterm.js cannot parse every CSS colour, so the canvas resolves the kit's tokens. */
function token(name: string): string {
  const context = document.createElement('canvas').getContext('2d')!;
  context.fillStyle = getComputedStyle(document.documentElement).getPropertyValue(name);
  context.fillRect(0, 0, 1, 1);
  const [r, g, b] = context.getImageData(0, 0, 1, 1).data;
  return `rgb(${r}, ${g}, ${b})`; // eslint-disable-line kubermatic/no-color-literals -- it is the token's own colour
}

function xtermTheme(dark: boolean): ITheme {
  const foreground = token('--foreground');
  const background = token('--background');
  return {
    ...(dark ? DARK : LIGHT),
    background, foreground, cursor: foreground, cursorAccent: background,
    selectionBackground: token('--primary'), selectionForeground: token('--primary-foreground'),
  };
}

interface Props {
  host: string;
  task: Task;
  active: boolean;
  /** Faster drawing with the graphics card, which fails on some Linux setups (desktop spec 2.2). */
  webgl: boolean;
  onStarted: (terminalId: string) => void;
  onEnded: (result: { code: number } | { error: string }) => void;
}

/** One interactive command. Everything it prints is untrusted: it sets no titles, opens no links and reaches no clipboard. */
export function Terminal({ host, task, active, webgl, onStarted, onEnded }: Props) {
  const element = useRef<HTMLDivElement>(null);
  const xterm = useRef<{ term: XTerm; fit: FitAddon }>(undefined);
  const callbacks = useRef({ onStarted, onEnded });
  callbacks.current = { onStarted, onEnded };
  const webglAtStart = useRef(webgl); // a change applies to new terminals
  const [paste, setPaste] = useState<string>();

  useEffect(() => {
    const term = new XTerm({
      fontFamily: 'ui-monospace, Menlo, "Noto Sans Mono", "DejaVu Sans Mono", monospace',
      fontSize: 13,
      scrollback: 10_000,
      minimumContrastRatio: 4.5,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(element.current!);
    if (webglAtStart.current) {
      try {
        const addon = new WebglAddon();
        addon.onContextLoss(() => addon.dispose()); // back to the DOM renderer
        term.loadAddon(addon);
      } catch {
        // no WebGL here; the DOM renderer stays
      }
    }
    // Several pasted lines run at once unless the program handles pasting
    // itself. Capturing on the parent comes before xterm.js's own listener.
    const container = element.current!;
    const onPaste = (event: ClipboardEvent) => {
      const text = event.clipboardData?.getData('text/plain') ?? '';
      if (!/[\r\n]/.test(text.replace(/\r?\n$/, '')) || term.modes.bracketedPasteMode || term.options.disableStdin) return;
      event.preventDefault();
      event.stopPropagation();
      setPaste(text);
    };
    container.addEventListener('paste', onPaste, true);
    fit.fit();
    xterm.current = { term, fit };
    let disposed = false;

    // StrictMode mounts twice in development; only the second mount may start a session.
    const start = setTimeout(() => {
      openTask(host, task, term.cols, term.rows).then(
        (id) => {
          callbacks.current.onStarted(id);
          onTerminal(id, (event) => {
            if (disposed) {
              if ('data' in event) void ackTerminal(id, event.data.length);
            } else if ('data' in event) {
              term.write(event.data, () => void ackTerminal(id, event.data.length));
            } else {
              term.options.cursorBlink = false;
              term.options.disableStdin = true;
              callbacks.current.onEnded({ code: event.exit });
            }
          });
          // After the session ended there is nothing to write to.
          term.onData((data) => void writeTerminal(id, data).catch(() => {}));
          term.onBinary((data) => void writeTerminal(id, data).catch(() => {}));
          term.onResize(({ cols, rows }) => void resizeTerminal(id, cols, rows).catch(() => {}));
          void resizeTerminal(id, term.cols, term.rows).catch(() => {});
        },
        (e: unknown) => callbacks.current.onEnded({ error: message(e) }),
      );
    });
    const observer = new ResizeObserver(() => {
      if (element.current?.offsetWidth) fit.fit(); // hidden tabs have no size
    });
    observer.observe(element.current!);
    return () => {
      disposed = true;
      clearTimeout(start);
      observer.disconnect();
      container.removeEventListener('paste', onPaste, true);
      term.dispose();
    };
  }, [host, task]);

  // The kit's provider sets the class on <html> after this component's effects,
  // and only then do the tokens have the new theme's values.
  useEffect(() => {
    const html = document.documentElement;
    const apply = () => {
      if (xterm.current) xterm.current.term.options.theme = xtermTheme(html.classList.contains('dark'));
    };
    apply();
    const observer = new MutationObserver(apply);
    observer.observe(html, { attributeFilter: ['class'] });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (active) xterm.current?.term.focus();
  }, [active]);

  return (
    <>
      <div ref={element} className="h-full w-full overflow-hidden" />
      <ConfirmDialog
        open={paste !== undefined}
        onOpenChange={(open) => !open && setPaste(undefined)}
        onConfirm={() => {
          if (paste !== undefined) xterm.current?.term.paste(paste);
          setPaste(undefined);
          xterm.current?.term.focus();
        }}
        title={`Paste ${paste?.trimEnd().split(/\r\n|\r|\n/).length} lines?`}
        description="The program in this terminal may run each line at once."
        confirmLabel="Paste"
      />
    </>
  );
}
