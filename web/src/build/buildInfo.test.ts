// @vitest-environment node
import { describe, expect, it } from "vitest";

import { DEFAULT_SOURCE_URL, resolveCommit, resolveSourceUrl } from "./buildInfo";

/**
 * The build-time settings behind the legal footer's source offer
 * (AGPL-3.0 §13).
 *
 * The offer must name the source of the program a user is actually running.
 * For a fork that is the fork's repository, not upstream — so the base URL is
 * a build setting (MOOV_SOURCE_URL), and the commit can be stamped by a build
 * that has no .git directory (a container build: MOOV_COMMIT).
 */

describe("resolveSourceUrl", () => {
  it("defaults to the upstream repository when unset or blank", () => {
    expect(resolveSourceUrl(undefined)).toBe(DEFAULT_SOURCE_URL);
    expect(resolveSourceUrl("")).toBe(DEFAULT_SOURCE_URL);
    expect(resolveSourceUrl("   ")).toBe(DEFAULT_SOURCE_URL);
    expect(DEFAULT_SOURCE_URL).toBe("https://github.com/GrupoNU/moov");
  });

  it("takes a fork's repository, normalising a trailing slash", () => {
    expect(resolveSourceUrl("https://git.example.org/acme/moov")).toBe(
      "https://git.example.org/acme/moov",
    );
    expect(resolveSourceUrl("https://git.example.org/acme/moov/")).toBe(
      "https://git.example.org/acme/moov",
    );
    expect(resolveSourceUrl("  https://git.example.org/acme/moov  ")).toBe(
      "https://git.example.org/acme/moov",
    );
  });

  it.each([
    ["plain http", "http://git.example.org/acme/moov"],
    ["a script URL", "javascript:alert(1)"],
    ["not a URL", "acme/moov"],
    ["a query string", "https://git.example.org/acme/moov?x=1"],
    ["a fragment", "https://git.example.org/acme/moov#readme"],
    ["embedded credentials", "https://user:pass@git.example.org/acme/moov"],
    ["inner whitespace", "https://git.example.org/acme moov"],
    ["a bare host", "https://git.example.org"],
  ])("refuses %s, failing the build rather than shipping a broken offer", (_, value) => {
    expect(() => resolveSourceUrl(value)).toThrow(/MOOV_SOURCE_URL/);
  });
});

describe("resolveCommit", () => {
  const git = (): string => "abc1234";
  const noGit = (): string => {
    throw new Error("not a git checkout");
  };

  it("prefers MOOV_COMMIT, which a container build passes in", () => {
    expect(resolveCommit("0123456789abcdef0123456789abcdef01234567", git)).toBe(
      "0123456789abcdef0123456789abcdef01234567",
    );
    expect(resolveCommit("  deadbee  ", git)).toBe("deadbee");
  });

  it("falls back to git when MOOV_COMMIT is unset, blank or the Dockerfile default", () => {
    expect(resolveCommit(undefined, git)).toBe("abc1234");
    expect(resolveCommit("", git)).toBe("abc1234");
    expect(resolveCommit("unknown", git)).toBe("abc1234");
  });

  it("is \"dev\" with neither, so a source tarball still builds", () => {
    expect(resolveCommit(undefined, noGit)).toBe("dev");
    expect(resolveCommit(undefined, () => "  ")).toBe("dev");
  });
});
