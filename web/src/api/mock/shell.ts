import type { ShellTicket } from "../types";

export interface ShellEvents {
  onStarted: () => void;
  onOutput: (data: Uint8Array) => void;
  onExit: (code: number) => void;
  onError: (code: string, message: string) => void;
  onClose: () => void;
}
export interface ShellHandle {
  /** Standard input: what the person typed (the terminal sends it as it comes). */
  send: (data: string) => void;
  resize: (cols: number, rows: number) => void;
  close: () => void;
}

const enc = new TextEncoder();

/**
 * A pretend shell for the mock backend: a prompt, a line editor (backspace, Ctrl-C, Ctrl-L), and a few commands.
 * Nothing is run; the answers are canned. It speaks the same events the real connection does.
 */
export function mockShell(ticket: ShellTicket, _size: { cols: number; rows: number }, ev: ShellEvents): ShellHandle {
  let line = "";
  let closed = false;
  // A sandbox's shell opens in /workspace; a service's in /app.
  const sandbox = /\/sandboxes\/([^/]+)\/shell/.exec(ticket.path)?.[1];
  const app = sandbox ? `sbx-${sandbox}` : `s-se-1${ticket.instance ? `-${ticket.instance}` : ""}`;
  const dir = sandbox ? "/workspace" : "/app";
  const prompt = `\x1b[32m${app}\x1b[0m:\x1b[34m${dir}\x1b[0m$ `;
  const out = (text: string) => !closed && ev.onOutput(enc.encode(text));
  const finish = (code: number) => {
    if (closed) return;
    ev.onExit(code);
    closed = true;
    ev.onClose();
  };

  const run = (cmd: string): string | "exit" => {
    const [name = "", ...args] = cmd.trim().split(/\s+/);
    switch (name) {
      case "":
        return "";
      case "help":
        return "Commands: help, ls, pwd, whoami, hostname, date, uname, env, echo, clear, exit\r\n";
      case "ls":
        return "Dockerfile  node_modules  package.json  server.js  transform.yaml\r\n";
      case "pwd":
        return `${dir}\r\n`;
      case "whoami":
        return "app\r\n";
      case "hostname":
        return `${app}\r\n`;
      case "date":
        return `${new Date().toUTCString()}\r\n`;
      case "uname":
        return "Linux\r\n";
      case "env":
        return "NODE_ENV=production\r\nPORT=8000\r\nSTRIPE_KEY=***\r\n";
      case "echo":
        return `${args.join(" ")}\r\n`;
      case "exit":
        return "exit";
      default:
        return `sh: ${name}: command not found\r\n`;
    }
  };

  // The server says it started a moment after the connection opens.
  const t = setTimeout(() => {
    if (closed) return;
    ev.onStarted();
    out(`Connected to ${app}. Type help for the commands this mock understands.\r\n${prompt}`);
  }, 250);

  return {
    send(data) {
      if (closed) return;
      for (const ch of data) {
        if (ch === "\r") {
          out("\r\n");
          const r = run(line);
          line = "";
          if (r === "exit") return finish(0);
          out(r + prompt);
        } else if (ch === "\x7f") {
          if (line) {
            line = line.slice(0, -1);
            out("\b \b");
          }
        } else if (ch === "\x03") {
          line = "";
          out(`^C\r\n${prompt}`);
        } else if (ch === "\x0c") {
          out(`\x1b[2J\x1b[H${prompt}${line}`);
        } else if (ch >= " ") {
          line += ch;
          out(ch);
        }
      }
    },
    resize() {},
    close() {
      clearTimeout(t);
      if (closed) return;
      closed = true;
      ev.onClose();
    },
  };
}
