/**
 * The error taxonomy.
 *
 * # Why this file exists
 *
 * The pilot's hard lesson, recorded in L2-pwa §4 (epic P4) and in the project's
 * history: our server answers a login from an unprovisioned mailbox with a
 * precise, actionable 403 —
 *
 *   "this mailbox authenticated correctly but is not provisioned in Muu;
 *    an administrator must add it with `muuctl account add` first"
 *
 * — and Bulwark rendered that as "an error occurred". The information was
 * there, on the wire, and the client threw it away. A user in that state
 * cannot possibly guess what to do.
 *
 * So the client's job is to preserve the DISTINCTION the server made. This
 * module turns a transport outcome into a closed set of kinds, and the UI maps
 * each kind to a message that tells the user what actually happened and what to
 * do next. The set is closed (a discriminated union) so that adding a kind
 * without translating it is a TYPE ERROR, not a generic fallback rendered to
 * someone's screen.
 */

/**
 * What went wrong, in terms the UI can act on.
 *
 * The names describe the USER'S situation, not the HTTP status, because that
 * is what the message has to explain.
 */
export type ApiErrorKind =
  /** The credentials were rejected by Dovecot. 401. */
  | "invalid-credentials"
  /**
   * The credentials were CORRECT, but the mailbox is not provisioned in Muu
   * (or is disabled). 403. This is the one the pilot lost, and the one whose
   * message must name the remedy: an administrator has to add the account.
   */
  | "not-provisioned"
  /**
   * The credentials were CORRECT, but this mailbox signs in through a
   * different address of the same installation (the host binding: each mail
   * domain has exactly one host). 403 with `code: "wrongHost"`, and `origin`
   * naming where to go when the server knows it.
   */
  | "wrong-host"
  /** Too many attempts; the lockout is active. 429, with Retry-After. */
  | "rate-limited"
  /** The server is reachable but broken, or the auth backend is down. 5xx. */
  | "server-error"
  /** The server could not be reached at all: offline, DNS, TLS, CORS. */
  | "network"
  /** The request was aborted (navigation, timeout). */
  | "aborted"
  /** A JMAP-level error the transport succeeded in delivering. */
  | "jmap"
  /** Anything genuinely unclassifiable — kept so the union is total. */
  | "unknown";

/**
 * An error with a kind the UI can switch on.
 *
 * `detail` carries the SERVER'S OWN message when it sent one (our server sends
 * RFC 7807 problem documents with a human-readable `detail`). The UI prefers
 * its own translated copy for the known kinds — a translated sentence beats an
 * English one from a daemon — but keeps the server's text for diagnostics and
 * for the kinds it cannot phrase better itself.
 */
export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  /** The HTTP status, when there was a response. */
  readonly status: number | undefined;
  /** The server's own explanation, when it sent one. */
  readonly detail: string | undefined;
  /** Seconds to wait, parsed from Retry-After on a 429. */
  readonly retryAfterSeconds: number | undefined;
  /**
   * For `wrong-host`: the origin (`https://host`) the mailbox signs in
   * through, when the server named one. Already validated by
   * {@link safeOrigin}: an https origin and nothing else, so it can become an
   * href without further checks.
   */
  readonly origin: string | undefined;

  constructor(
    kind: ApiErrorKind,
    message: string,
    options: {
      status?: number;
      detail?: string;
      retryAfterSeconds?: number;
      origin?: string;
      cause?: unknown;
    } = {},
  ) {
    super(message, options.cause !== undefined ? { cause: options.cause } : undefined);
    this.name = "ApiError";
    this.kind = kind;
    this.status = options.status;
    this.detail = options.detail;
    this.retryAfterSeconds = options.retryAfterSeconds;
    this.origin = options.origin;
  }
}

/** The `code` the server puts on the wrong-host 403 (jmaphttp hostbinding.go). */
export const WRONG_HOST_CODE = "wrongHost";

/**
 * Reduces a server-supplied origin to `https://host[:port]`, or undefined.
 *
 * The value becomes a link the user clicks, so it is never trusted as text:
 * only an https URL is accepted, and only its origin survives — no path, no
 * query, no credentials, no `javascript:`.
 */
export function safeOrigin(raw: unknown): string | undefined {
  if (typeof raw !== "string" || raw === "") return undefined;
  try {
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.username !== "" || url.password !== "") return undefined;
    return url.origin;
  } catch {
    return undefined;
  }
}

/** The fields of a problem document this client reads. */
interface ProblemFields {
  readonly detail?: string;
  readonly code?: string;
  readonly origin?: string;
}

/** Reads a problem body once; never throws. */
async function readProblem(response: Response): Promise<ProblemFields> {
  const contentType = response.headers.get("Content-Type") ?? "";
  if (!contentType.includes("json")) return {};
  try {
    const body: unknown = await response.json();
    if (typeof body !== "object" || body === null) return {};
    const record = body as Record<string, unknown>;
    const detail = typeof record.detail === "string" ? record.detail.trim() : "";
    const code = typeof record.code === "string" ? record.code : "";
    const origin = safeOrigin(record.origin);
    return {
      ...(detail !== "" ? { detail } : {}),
      ...(code !== "" ? { code } : {}),
      ...(origin !== undefined ? { origin } : {}),
    };
  } catch {
    return {};
  }
}

/**
 * Classifies an HTTP response into a kind.
 *
 * The mapping is the inverse of what internal/jmaphttp/auth.go writes, and the
 * comments name the server function responsible for each status so the two can
 * be checked against each other by a reader.
 */
export function kindForStatus(status: number): ApiErrorKind {
  // 401 — Authenticator.challenge: Dovecot rejected the password, or no
  // credentials were sent.
  if (status === 401) return "invalid-credentials";
  // 403 — Authenticator.requireProvisioned: the LOGIN succeeded and the
  // account is absent from the store or disabled. THE distinction the pilot
  // lost.
  if (status === 403) return "not-provisioned";
  // 429 — Authenticator.tooMany, or the maxConcurrentRequests gate.
  if (status === 429) return "rate-limited";
  // 503 is the auth backend being unreachable (Dovecot down); every other 5xx
  // is the server itself. Both are "not your fault, try later".
  if (status >= 500) return "server-error";
  return "unknown";
}

/**
 * Reads the `detail` of an RFC 7807 problem document, if the response carries
 * one.
 *
 * Never throws: a body that is not a problem document simply yields undefined,
 * and the caller falls back to its own copy.
 */
export async function readProblemDetail(response: Response): Promise<string | undefined> {
  const contentType = response.headers.get("Content-Type") ?? "";
  if (!contentType.includes("json")) return undefined;
  try {
    const body: unknown = await response.json();
    if (typeof body === "object" && body !== null) {
      const detail = (body as Record<string, unknown>).detail;
      if (typeof detail === "string" && detail.trim() !== "") {
        return detail.trim();
      }
    }
  } catch {
    // A truncated or non-JSON body is not itself an error worth reporting.
  }
  return undefined;
}

/** Parses Retry-After (delta-seconds form, which is what our server sends). */
export function parseRetryAfter(response: Response): number | undefined {
  const raw = response.headers.get("Retry-After");
  if (raw === null) return undefined;
  const seconds = Number.parseInt(raw.trim(), 10);
  return Number.isFinite(seconds) && seconds >= 0 ? seconds : undefined;
}

/**
 * Builds an ApiError from a failed HTTP response, reading the problem body.
 */
export async function apiErrorFromResponse(response: Response): Promise<ApiError> {
  const { detail, code, origin } = await readProblem(response);
  // A 403 is `not-provisioned` unless the server said it is the host
  // binding: same status, different remedy (go elsewhere vs. ask an admin).
  const kind =
    response.status === 403 && code === WRONG_HOST_CODE
      ? "wrong-host"
      : kindForStatus(response.status);
  const retryAfterSeconds = parseRetryAfter(response);
  return new ApiError(kind, detail ?? `HTTP ${response.status}`, {
    status: response.status,
    ...(detail !== undefined ? { detail } : {}),
    ...(retryAfterSeconds !== undefined ? { retryAfterSeconds } : {}),
    ...(kind === "wrong-host" && origin !== undefined ? { origin } : {}),
  });
}

/**
 * Whether a thrown value is an aborted request.
 *
 * By name, never `instanceof DOMException`: a phone's runtime may lack that
 * class, and then the check itself throws instead of classifying. The name is
 * what the Fetch and DOM standards fix.
 */
function isAbort(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { readonly name?: unknown }).name === "AbortError"
  );
}

/**
 * Classifies a thrown value from `fetch`.
 *
 * `fetch` rejects with a TypeError for every transport failure — offline, DNS,
 * TLS, and a CORS refusal — which are indistinguishable to script by design.
 * They collapse to "network", and the UI's message for it says "could not
 * reach the server", which is true for all of them.
 */
export function apiErrorFromThrown(error: unknown): ApiError {
  if (error instanceof ApiError) return error;
  if (isAbort(error)) {
    return new ApiError("aborted", "The request was cancelled.", { cause: error });
  }
  if (error instanceof TypeError) {
    return new ApiError("network", "The server could not be reached.", { cause: error });
  }
  return new ApiError("unknown", error instanceof Error ? error.message : String(error), {
    cause: error,
  });
}
