/**
 * The host globals @muu/core uses — the COMPLETE list.
 *
 * ECMAScript itself comes from `lib: ["ES2022"]`. Everything else a module in
 * this package touches is declared here, with only the members it uses, so a
 * new dependency on the runtime is a visible change to this file and to the
 * table in README.md rather than something a phone discovers.
 *
 * Only this package's own compilation reads the file (tsconfig.src.json). A
 * consumer type-checks the same sources against its real globals: `lib.dom` in
 * web/, React Native's types in the mobile app.
 */

declare function setTimeout(callback: () => void, ms?: number): number;
declare function clearTimeout(id: number | undefined): void;

/** Base64 of a binary string (one byte per character). */
declare function btoa(binary: string): string;

declare const TextEncoder: new () => {
  /** UTF-8. */
  encode(text: string): Uint8Array;
};

interface URL {
  readonly href: string;
  readonly origin: string;
  readonly protocol: string;
  readonly username: string;
  readonly password: string;
  readonly host: string;
  readonly hostname: string;
  readonly pathname: string;
  readonly search: string;
}
declare const URL: new (url: string, base?: string) => URL;

/** Opaque: the package passes signals along and never reads one. */
interface AbortSignal {
  readonly aborted: boolean;
}

/** Opaque: the package hands a downloaded blob to its caller untouched. */
interface Blob {
  readonly size: number;
  readonly type: string;
}

interface RequestInit {
  readonly method?: string;
  readonly headers?: Readonly<Record<string, string>>;
  readonly body?: string;
  readonly signal?: AbortSignal | null;
  readonly credentials?: "omit";
}

interface Response {
  readonly ok: boolean;
  readonly status: number;
  readonly headers: { get(name: string): string | null };
  json(): Promise<unknown>;
  blob(): Promise<Blob>;
}

declare function fetch(url: string, init?: RequestInit): Promise<Response>;

declare const AbortController: new () => {
  readonly signal: AbortSignal;
  abort(): void;
};
