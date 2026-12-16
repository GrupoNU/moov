/*
 * Collects the license texts of the npm packages the PWA ships.
 *
 * The bundle a browser downloads contains third-party code (React, DOMPurify
 * and their runtime dependencies), and their licenses require the notice to
 * travel with it. "What ships" is `npm ls --omit=dev --all`: the production
 * dependency tree, never the toolchain (Vite, Vitest, ESLint), which does not
 * reach a user.
 *
 * Every package must carry a license file: a package without one stops the
 * build, because a notice set that looks complete is never re-checked.
 *
 * Usage (from web/):  node tools/third-party-licenses.mjs OUT_DIR
 * Output: OUT_DIR/<name>@<version>/<license files> and OUT_DIR/PACKAGES.txt.
 * No dependencies beyond Node itself.
 */

import { execSync } from "node:child_process";
import { copyFileSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { argv, cwd, exit } from "node:process";
import { fileURLToPath } from "node:url";

const LICENSE_NAME = /^(licen[cs]e|copying|notice|patents)([.-][a-z0-9.-]*)?$/i;

/** Whether a file name is a conventional license or notice file. */
export function isLicenseFile(name) {
  return LICENSE_NAME.test(name) && !/\.(c|m)?[jt]s$/i.test(name);
}

/** The dependency directories of `npm ls --parseable` output, minus the project. */
export function packageDirsFromNpmLs(output, projectDir) {
  const dirs = new Set();
  for (const raw of output.split(/\r?\n/)) {
    const line = raw.trim();
    if (line === "" || resolve(line) === resolve(projectDir)) continue;
    dirs.add(line);
  }
  return [...dirs];
}

/** Copies each package's license files into outDir and writes PACKAGES.txt. */
export function collectLicenses({ packageDirs, outDir }) {
  const rows = [];
  const missing = [];
  for (const dir of packageDirs) {
    const meta = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
    const licenses = readdirSync(dir, { withFileTypes: true })
      .filter((entry) => entry.isFile() && isLicenseFile(entry.name))
      .map((entry) => entry.name);
    if (licenses.length === 0) {
      missing.push(`${meta.name}@${meta.version}`);
      continue;
    }
    const target = join(outDir, `${meta.name}@${meta.version}`);
    mkdirSync(target, { recursive: true });
    for (const file of licenses) copyFileSync(join(dir, file), join(target, file));
    const license = typeof meta.license === "string" ? meta.license : "see license file";
    rows.push(`${meta.name} ${meta.version} ${license}`);
  }
  if (missing.length > 0) {
    throw new Error(`no license file shipped by: ${missing.join(", ")}`);
  }
  rows.sort();
  mkdirSync(outDir, { recursive: true });
  writeFileSync(
    join(outDir, "PACKAGES.txt"),
    [
      "# npm packages bundled into the Moov PWA (name version license),",
      "# with the license files shipped next to this file.",
      ...rows,
      "",
    ].join("\n"),
  );
  return rows.length;
}

function main() {
  const outDir = argv[2];
  if (outDir === undefined) {
    console.error("usage: node tools/third-party-licenses.mjs OUT_DIR");
    exit(2);
  }
  const project = cwd();
  // A fixed command line with no interpolated input, run through the shell so
  // that npm's Windows shim (npm.cmd) resolves too.
  const output = execSync("npm ls --omit=dev --all --parseable", { encoding: "utf8" });
  const count = collectLicenses({ packageDirs: packageDirsFromNpmLs(output, project), outDir });
  console.log(`third-party-licenses: ${count} packages -> ${outDir}`);
}

if (resolve(fileURLToPath(import.meta.url)) === resolve(argv[1] ?? "")) {
  main();
}
