// @vitest-environment node
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import { collectLicenses, isLicenseFile, productionPackageDirs } from "./third-party-licenses.mjs";

/** A throwaway package directory with the given files. */
function pkg(root, name, version, files, license = "MIT") {
  const dir = join(root, "node_modules", name);
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, "package.json"), JSON.stringify({ name, version, license }));
  for (const [file, body] of Object.entries(files)) writeFileSync(join(dir, file), body);
  return dir;
}

describe("isLicenseFile", () => {
  it.each([
    ["LICENSE", true],
    ["LICENSE.md", true],
    ["license.txt", true],
    ["LICENCE", true],
    ["LICENSE-MIT", true],
    ["COPYING", true],
    ["NOTICE", true],
    ["README.md", false],
    ["license.js", false],
    ["package.json", false],
  ])("%s -> %s", (name, want) => {
    expect(isLicenseFile(name)).toBe(want);
  });
});

describe("productionPackageDirs", () => {
  const project = join("src", "web");
  const lock = (packages) => ({ packages: { "": { name: "@muu/web" }, ...packages } });

  it("lists production packages, nested ones included, and nothing else", () => {
    const dirs = productionPackageDirs(
      lock({
        "../packages/core": { name: "@muu/core" },
        "node_modules/@muu/core": { resolved: "../packages/core", link: true },
        "node_modules/react": {},
        "node_modules/react/node_modules/nested": {},
        "node_modules/@types/trusted-types": { devOptional: true },
        "node_modules/vite": { dev: true },
      }),
      project,
      () => true,
    );
    expect(dirs).toEqual([
      join(project, "node_modules/react"),
      join(project, "node_modules/react/node_modules/nested"),
      join(project, "node_modules/@types/trusted-types"),
    ]);
  });

  it("covers what a linked package would bring in", () => {
    expect(
      productionPackageDirs(lock({ "../packages/core/node_modules/dep": {} }), project, () => true),
    ).toEqual([join("src", "packages/core/node_modules/dep")]);
  });

  it("tolerates an absent optional package and refuses any other absence", () => {
    const none = () => false;
    expect(productionPackageDirs(lock({ "node_modules/o": { optional: true } }), project, none)).toEqual([]);
    expect(() => productionPackageDirs(lock({ "node_modules/react": {} }), project, none)).toThrow(
      "node_modules/react",
    );
  });
});

describe("collectLicenses", () => {
  it("copies each package's license texts and writes an index", () => {
    const root = mkdtempSync(join(tmpdir(), "muu-licenses-"));
    const react = pkg(root, "react", "18.3.1", { LICENSE: "MIT react", "index.js": "x" });
    const scoped = pkg(root, "@types/trusted-types", "2.0.7", { "LICENSE.md": "MIT types" });
    const out = join(root, "out");

    collectLicenses({ packageDirs: [react, scoped], outDir: out });

    expect(readFileSync(join(out, "react@18.3.1", "LICENSE"), "utf8")).toBe("MIT react");
    expect(readFileSync(join(out, "@types", "trusted-types@2.0.7", "LICENSE.md"), "utf8")).toBe(
      "MIT types",
    );
    expect(existsSync(join(out, "react@18.3.1", "index.js"))).toBe(false);

    const index = readFileSync(join(out, "PACKAGES.txt"), "utf8");
    expect(index).toContain("@types/trusted-types 2.0.7 MIT");
    expect(index).toContain("react 18.3.1 MIT");
  });

  it("fails on a package that ships no license text", () => {
    // An incomplete notice set must stop the build: nobody re-checks a list
    // that looked complete.
    const root = mkdtempSync(join(tmpdir(), "muu-licenses-"));
    const bare = pkg(root, "bare", "1.0.0", { "index.js": "x" });
    expect(() => collectLicenses({ packageDirs: [bare], outDir: join(root, "out") })).toThrow(/bare/);
  });
});
