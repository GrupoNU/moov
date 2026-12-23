import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError, apiErrorFromResponse, safeOrigin } from "@muu/core/api/errors";
import { messageForError } from "@muu/core/api/errorMessages";
import { JmapClient, type JmapSession } from "@muu/core/api/jmap";
import { BrandingProvider } from "../branding/BrandingProvider";
import { MUU_DEFAULT_BRANDING } from "@muu/core/branding/branding";
import { I18nProvider } from "../i18n/I18nProvider";
import { brandName, en, es, type Strings } from "@muu/core/i18n/strings";
import type { Translation } from "@muu/core/i18n/translation";
import { LoginScreen } from "../screens/login/LoginScreen";
import { jsonResponse, recordingFetch } from "@muu/core/testing/delegatedFetch";
import { AuthProvider, useAuth } from "./AuthProvider";
import type { SessionStorageLike } from "./session";

/**
 * The host binding seen from the PWA: each mail domain signs in through
 * exactly one address of the installation. The server answers a mailbox at
 * the wrong address with a 403 `{code: "wrongHost", origin}` AFTER its
 * credentials were proven (internal/jmaphttp/hostbinding.go). The client must
 * (a) tell that 403 apart from not-provisioned, (b) say where to go, with a
 * link the user clicks — never an automatic redirect — and (c) end a session
 * that starts receiving it exactly as a sign-out does.
 */

const ORIGIN = "https://mail.acme.example";

function problem(status: number, body: Record<string, unknown>): Response {
  return jsonResponse(status, JSON.stringify(body));
}

function wrongHostResponse(origin?: string): Response {
  return problem(403, {
    type: "about:blank",
    status: 403,
    code: "wrongHost",
    detail: "this mailbox does not sign in through this address",
    ...(origin !== undefined ? { origin } : {}),
  });
}

function translationFor(strings: Strings): Translation {
  return {
    locale: "en",
    brand: MUU_DEFAULT_BRANDING.name,
    t: (key) => {
      const value = strings[key];
      return typeof value === "function"
        ? (value as (b: unknown) => string)(brandName(MUU_DEFAULT_BRANDING.name))
        : value;
    },
    format: (key, ...args) => (strings[key] as unknown as (...a: unknown[]) => string)(...args),
  };
}

describe("classifying the wrong-host 403", () => {
  it("is its own kind, carrying the origin", async () => {
    const error = await apiErrorFromResponse(wrongHostResponse(ORIGIN));
    expect(error.kind).toBe("wrong-host");
    expect(error.status).toBe(403);
    expect(error.origin).toBe(ORIGIN);
  });

  it("is still wrong-host without an origin (a generic address)", async () => {
    const error = await apiErrorFromResponse(wrongHostResponse());
    expect(error.kind).toBe("wrong-host");
    expect(error.origin).toBeUndefined();
  });

  it("leaves every other 403 as not-provisioned", async () => {
    const plain = await apiErrorFromResponse(problem(403, { status: 403, detail: "no" }));
    expect(plain.kind).toBe("not-provisioned");
    const suspended = await apiErrorFromResponse(
      problem(403, { status: 403, code: "suspended", origin: ORIGIN }),
    );
    expect(suspended.kind).toBe("not-provisioned");
    expect(suspended.origin).toBeUndefined();
  });

  it("never turns a hostile origin into a link", async () => {
    for (const bad of [
      "javascript:alert(1)",
      "http://mail.acme.example",
      "https://user:pw@mail.acme.example",
      "mail.acme.example",
      "",
    ]) {
      expect(safeOrigin(bad), bad).toBeUndefined();
      const error = await apiErrorFromResponse(wrongHostResponse(bad));
      expect(error.origin, bad).toBeUndefined();
    }
    // Only the origin survives a path or query.
    expect(safeOrigin("https://mail.acme.example/x?y=1#z")).toBe(ORIGIN);
  });
});

describe("the wrong-host message", () => {
  it.each([
    ["en", en],
    ["es", es],
  ])("names the address and links to it in %s", (_name, strings) => {
    const message = messageForError(
      new ApiError("wrong-host", "x", { status: 403, origin: ORIGIN }),
      translationFor(strings),
    );
    expect(message.title).toContain("mail.acme.example");
    expect(message.action?.href).toBe(ORIGIN);
    expect(message.action?.label).toContain("mail.acme.example");
    expect(message.suggestsAdministrator).toBe(false);
    expect(message.retryable).toBe(false);
  });

  it("says it in Spanish", () => {
    const message = messageForError(
      new ApiError("wrong-host", "x", { status: 403, origin: ORIGIN }),
      translationFor(es),
    );
    expect(message.title).toBe("Tu cuenta entra por mail.acme.example");
  });

  it("points to the administrator when no address is known", () => {
    const message = messageForError(new ApiError("wrong-host", "x", { status: 403 }), translationFor(en));
    expect(message.action).toBeUndefined();
    expect(message.suggestsAdministrator).toBe(true);
    expect(message.body.toLowerCase()).toContain("administrator");
  });
});

describe("the client's wrong-host hook", () => {
  it("fires before the error is thrown, and the 401 hook does not", async () => {
    const onWrongHost = vi.fn();
    const onUnauthorized = vi.fn();
    const { fetchImpl } = recordingFetch(() => wrongHostResponse(ORIGIN));
    const client = new JmapClient(
      { username: "ana@acme.example", password: "pw" },
      { fetchImpl, onWrongHost, onUnauthorized },
    );
    await expect(client.fetchSession()).rejects.toMatchObject({ kind: "wrong-host" });
    expect(onWrongHost).toHaveBeenCalledTimes(1);
    expect((onWrongHost.mock.calls[0]?.[0] as ApiError).origin).toBe(ORIGIN);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("does not fire on a plain 403", async () => {
    const onWrongHost = vi.fn();
    const { fetchImpl } = recordingFetch(() => problem(403, { status: 403, detail: "no" }));
    const client = new JmapClient({ username: "a@b.example", password: "pw" }, { fetchImpl, onWrongHost });
    await expect(client.fetchSession()).rejects.toThrow();
    expect(onWrongHost).not.toHaveBeenCalled();
  });
});

// --- the screens -------------------------------------------------------------

const FAKE_SESSION = {
  capabilities: {},
  accounts: {},
  primaryAccounts: {},
  username: "ana@acme.example",
  apiUrl: "/jmap/api",
  downloadUrl: "",
  uploadUrl: "",
  eventSourceUrl: "",
  state: "s1",
} as unknown as JmapSession;

function memoryStorage(seed?: string): SessionStorageLike & { value: () => string | undefined } {
  let value = seed;
  return {
    getItem: () => value ?? null,
    setItem: (_key: string, next: string) => {
      value = next;
    },
    removeItem: () => {
      value = undefined;
    },
    value: () => value,
  };
}

const wrongHostError = (): ApiError =>
  new ApiError("wrong-host", "x", { status: 403, origin: ORIGIN });

describe("the login screen", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/");
  });

  it("explains where the account signs in, with a link the user clicks", async () => {
    const user = userEvent.setup();
    render(
      <I18nProvider locale="es">
        <BrandingProvider branding={MUU_DEFAULT_BRANDING}>
          <AuthProvider
            skipRestore
            storage={memoryStorage()}
            authenticateImpl={(() => Promise.reject(wrongHostError()))}
          >
            <LoginScreen />
          </AuthProvider>
        </BrandingProvider>
      </I18nProvider>,
    );
    await user.type(screen.getByLabelText(es["login.emailLabel"]), "ana@acme.example");
    await user.type(screen.getByLabelText(es["login.passwordLabel"]), "pw");
    await user.click(screen.getByRole("button", { name: es["login.submit"] }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Tu cuenta entra por mail.acme.example");
    const link = screen.getByRole("link", { name: "Ir a mail.acme.example" });
    expect(link).toHaveAttribute("href", ORIGIN);
    // No automatic redirect: the page is still the login form.
    expect(window.location.pathname).toBe("/");
  });
});

function Probe(): React.JSX.Element {
  const { state, onWrongHost } = useAuth();
  return (
    <div>
      <span data-testid="status">{state.status}</span>
      <span data-testid="error">{state.status === "anonymous" ? (state.error?.kind ?? "") : ""}</span>
      <button type="button" onClick={() => { onWrongHost(wrongHostError()); }}>
        force403
      </button>
    </div>
  );
}

async function status(expected: string): Promise<void> {
  await waitFor(() => {
    expect(screen.getByTestId("status").textContent).toBe(expected);
  });
}

describe("a session that starts receiving the wrong-host 403", () => {
  it("is signed out cleanly: credential dropped, local data wiped, reason kept", async () => {
    const wipe = vi.fn(() => Promise.resolve());
    const storage = memoryStorage(
      JSON.stringify({ kind: "basic", username: "ana@acme.example", password: "pw" }),
    );
    render(
      <AuthProvider
        storage={storage}
        authenticateImpl={(() => Promise.resolve({ client: {} as never, session: FAKE_SESSION }))}
        wipeImpl={wipe}
      >
        <Probe />
      </AuthProvider>,
    );
    await status("authenticated");

    act(() => {
      screen.getByRole("button", { name: "force403" }).click();
    });

    await status("anonymous");
    expect(screen.getByTestId("error").textContent).toBe("wrong-host");
    expect(storage.value()).toBeUndefined();
    expect(wipe).toHaveBeenCalledTimes(1);
  });

  it("on restore, surfaces the message instead of a silent login form", async () => {
    const wipe = vi.fn(() => Promise.resolve());
    const storage = memoryStorage(
      JSON.stringify({ kind: "basic", username: "ana@acme.example", password: "pw" }),
    );
    render(
      <AuthProvider
        storage={storage}
        authenticateImpl={(() => Promise.reject(wrongHostError()))}
        wipeImpl={wipe}
      >
        <Probe />
      </AuthProvider>,
    );
    await status("anonymous");
    expect(screen.getByTestId("error").textContent).toBe("wrong-host");
    expect(storage.value()).toBeUndefined();
    expect(wipe).toHaveBeenCalledTimes(1);
  });

  it("ends a delegated session server-side too", async () => {
    const wipe = vi.fn(() => Promise.resolve());
    const { fetchImpl, seen } = recordingFetch(() => jsonResponse(204, ""));
    const storage = memoryStorage(
      JSON.stringify({
        kind: "bearer",
        username: "expo@eventos.example.test",
        token: `mds1_${"T".repeat(43)}`,
        expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
        renewAfter: new Date(Date.now() + 1_800_000).toISOString(),
        absoluteExpiresAt: new Date(Date.now() + 6 * 24 * 3_600_000).toISOString(),
        readOnly: false,
      }),
    );
    render(
      <AuthProvider
        storage={storage}
        authenticateImpl={(() => Promise.resolve({ client: {} as never, session: FAKE_SESSION }))}
        fetchImpl={fetchImpl}
        wipeImpl={wipe}
      >
        <Probe />
      </AuthProvider>,
    );
    await status("authenticated");
    act(() => {
      screen.getByRole("button", { name: "force403" }).click();
    });
    await status("anonymous");
    expect(screen.getByTestId("error").textContent).toBe("wrong-host");
    expect(wipe).toHaveBeenCalledTimes(1);
    await waitFor(() => {
      expect(seen.some((r) => r.url.includes("/auth/delegated/logout"))).toBe(true);
    });
  });
});
