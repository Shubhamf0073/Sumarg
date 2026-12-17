import createClient, { type Middleware } from "openapi-fetch";
import { installId } from "../session/install";
import { clearSession, currentToken, setMustChangePin } from "../session/store";
import type { paths } from "./schema";

export const BASE_URL = process.env.EXPO_PUBLIC_API_URL ?? "https://sumarg.previasoftwares.com";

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
    // The PIN an admin set must be changed first (docs/05 §10): the root layout moves to the change screen.
    if (response.status === 403) {
      const body = (await response
        .clone()
        .json()
        .catch(() => null)) as { code?: string } | null;
      if (body?.code === "secret_change_required") await setMustChangePin(true);
    }
    return response;
  },
};

export const api = createClient<paths>({ baseUrl: BASE_URL });
api.use(auth);
