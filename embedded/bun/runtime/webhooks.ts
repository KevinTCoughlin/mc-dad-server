// HTTP webhook server using Bun.serve with route matching.

import type { WebhookRoute } from "./types";

// Bun's default limit is 128 MB. Reading a body anywhere near that under the
// 512 MB memory limit start.sh sets aborts the whole sidecar, so one request
// to any route could take it down.
const MAX_BODY_BYTES = 1024 * 1024;

/**
 * A port from the environment: a whole number from 1 to 65535, or undefined
 * when the variable is unset or empty. Anything else (a typo) is undefined
 * too, with a warning, so the caller's default applies, as for
 * MC_ADMIN_PORT. parseInt read "abc" as NaN, which no range check caught,
 * and "8080x" as 8080.
 */
export function envPort(name: string): number | undefined {
  const raw = process.env[name]?.trim();
  if (raw === undefined || raw === "") return undefined;
  const value = /^\d+$/.test(raw) ? Number(raw) : NaN;
  if (!(value >= 1 && value <= 65535)) {
    console.warn(`[mc-scripts] ${name}="${raw}" is not a port from 1 to 65535, using the default`);
    return undefined;
  }
  return value;
}

export class WebhookServer {
  private routes: WebhookRoute[] = [];
  private server: ReturnType<typeof Bun.serve> | null = null;

  addRoute(route: WebhookRoute): void {
    this.routes.push(route);
  }

  start(port?: number): void {
    if (this.server) {
      console.warn("[mc-scripts] Webhook server already running");
      return;
    }

    // Env vars override script-provided values (admin authority)
    const resolvedPort = envPort("WEBHOOK_PORT") ?? port ?? 9090;
    // An empty WEBHOOK_HOST (a `WEBHOOK_HOST=` line in .env) is the default.
    // Bun.serve binds an empty hostname to every interface.
    const hostname = process.env.WEBHOOK_HOST?.trim() || "127.0.0.1";

    if (resolvedPort < 1024 || resolvedPort > 65535) {
      console.error(`[mc-scripts] Invalid webhook port ${resolvedPort} (must be 1024-65535)`);
      return;
    }

    if (hostname !== "127.0.0.1" && hostname !== "localhost" && hostname !== "::1") {
      console.warn(`[mc-scripts] WARNING: Webhook binding to non-localhost address: ${hostname}`);
    }

    try {
      this.server = this.serve(hostname, resolvedPort);
    } catch (err) {
      // Usually the port is taken. Say how to move it instead of failing the
      // script that called start().
      const reason = err instanceof Error ? err.message : String(err);
      console.error(
        `[mc-scripts] Webhook server could not listen on ${hostname}:${resolvedPort} (${reason}). ` +
          `Set WEBHOOK_PORT in bun-scripts/.env to use another port.`,
      );
      return;
    }

    console.log(`[mc-scripts] Webhook server listening on ${hostname}:${resolvedPort}`);
  }

  private serve(hostname: string, port: number): ReturnType<typeof Bun.serve> {
    return Bun.serve({
      port,
      hostname,
      maxRequestBodySize: MAX_BODY_BYTES,
      fetch: async (req) => {
        const url = new URL(req.url);
        const method = req.method.toUpperCase();

        for (const route of this.routes) {
          if (route.path === url.pathname && route.method === method) {
            try {
              return await route.handler(req);
            } catch (err) {
              console.error(`[mc-scripts] Webhook handler error (${route.method} ${route.path}):`, err);
              return new Response("Internal Server Error", { status: 500 });
            }
          }
        }

        return new Response("Not Found", { status: 404 });
      },
    });
  }

  stop(): void {
    if (this.server) {
      this.server.stop();
      this.server = null;
    }
  }
}
