import createClient, { type Middleware } from "openapi-fetch";
import { installId } from "../session/install";
import { clearSession, currentPrincipal, currentToken, setMustChangePin } from "../session/store";
import type { paths } from "./schema";

export const BASE_URL = process.env.EXPO_PUBLIC_API_URL ?? "https://sumarg.previasoftwares.com";

/** How long a request may take before the app gives up and shows "Could not reach Sumarg". */
export const REQUEST_TIMEOUT_MS = 20_000;

export class RequestTimeout extends Error {
  constructor() {
    super("request timed out");
    this.name = "RequestTimeout";
  }
}

/**
 * fetch with a time limit. A request lost on the way (a stalled tunnel connection, a dead mobile network) otherwise
 * never settles and the screen spins forever. It aborts the request and rejects even if the platform ignores the abort.
 */
export function timedFetch(
  ms: number = REQUEST_TIMEOUT_MS,
  base: (input: Request) => Promise<Response> = (input) => globalThis.fetch(input),
): (input: Request) => Promise<Response> {
  return (input) => {
    const ctl = new AbortController();
    input.signal?.addEventListener("abort", () => ctl.abort());
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<never>((_, reject) => {
      timer = setTimeout(() => {
        ctl.abort();
        reject(new RequestTimeout());
      }, ms);
    });
    return Promise.race([base(new Request(input, { signal: ctl.signal })), timeout]).finally(() =>
      clearTimeout(timer),
    );
  };
}

const auth: Middleware = {
  async onRequest({ request }) {
    const token = currentToken();
    if (token) request.headers.set("Authorization", `Bearer ${token}`);
    // Every app session is bound to this install (docs/05 §10).
    request.headers.set("X-Install-Id", await installId());
    return request;
  },
  async onResponse({ request, response }) {
    // Expired or revoked session: drop it; the root layout redirects to login. A 401 to a sign-in call is a wrong
    // code, not a lost session.
    if (response.status === 401 && !new URL(request.url).pathname.startsWith("/api/auth/app/")) {
      await clearSession();
    }
    // The PIN an admin set must be changed first (docs/05 §10): the root layout moves to the change screen. A staff
    // user's password an admin set is changed on the portal, so the staff app signs out (M8R.27).
    if (response.status === 403 && !new URL(request.url).pathname.startsWith("/api/auth/app/")) {
      const body = (await response
        .clone()
        .json()
        .catch(() => null)) as { code?: string } | null;
      if (body?.code === "secret_change_required") {
        if (currentPrincipal() === "staff") {
          // Best effort: end the session on the server too (it may only reach /me and logout until it expires).
          const headers = new Headers(request.headers);
          headers.delete("Content-Type");
          await globalThis
            .fetch(`${BASE_URL}/api/auth/logout`, { method: "POST", headers })
            .catch(() => undefined);
          await clearSession();
        } else await setMustChangePin(true);
      }
    }
    return response;
  },
};

export const api = createClient<paths>({ baseUrl: BASE_URL, fetch: timedFetch() });
api.use(auth);
