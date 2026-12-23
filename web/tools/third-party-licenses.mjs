/*
 * Collects the license texts of the npm packages the PWA ships.
 *
 * The bundle a browser downloads contains third-party code (React, DOMPurify
 * and their runtime dependencies), and their licenses require the notice to
 * travel with it. "What ships" is every package of package-lock.json that npm
 * did not mark as development-only: the production dependency tree, never the
 * toolchain (Vite, Vitest, ESLint), which does not reach a user.
 *
 * The lockfile rather than `npm ls`: @muu/core is linked from packages/core,
 * and `npm ls` exits with an error when a linked package's own toolchain is not
 * installed, which in the image it never is.
 *
 * Every package must carry a license file: a package without one stops the
 * build, because a notice set that looks complete is never re-checked.
 *
 * Usage (from web/):  node tools/third-party-licenses.mjs OUT_DIR
 * Output: OUT_DIR/<name>@<version>/<license files> and OUT_DIR/PACKAGES.txt.
 * No dependencies beyond Node itself.
 */

import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { argv, cwd, exit } from "node:process";
import { fileURLToPath } from "node:url";

const LICENSE_NAME = /^(licen[cs]e|copying|notice|patents)([.-][a-z0-9.-]*)?$/i;

/** Whether a file name is a conventional license or notice file. */
export function isLicenseFile(name) {
  return LICENSE_NAME.test(name) && !/\.(c|m)?[jt]s$/i.test(name);
}

/**
 * The installed directories of a lockfile's production packages.
 *
 * Skipped: the project itself, Muu's own linked packages (first-party, under
 * LICENSE) and anything development-only. An optional package may be absent on
 * this platform; any other absence is an incomplete install, and an error.
 */
export function productionPackageDirs(lock, projectDir, exists = existsSync) {
  const dirs = [];
  const absent = [];
  for (const [path, entry] of Object.entries(lock.packages)) {
    if (!path.includes("node_modules/") || entry.link === true || entry.dev === true) continue;
    const dir = join(projectDir, path);
    if (exists(dir)) dirs.push(dir);
    else if (entry.optional !== true && entry.devOptional !== true) absent.push(path);
  }
  if (absent.length > 0) throw new Error(`not installed: ${absent.join(", ")}`);
  return dirs;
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
      "# npm packages bundled into the Muu PWA (name version license),",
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
  const lock = JSON.parse(readFileSync(join(project, "package-lock.json"), "utf8"));
  const count = collectLicenses({ packageDirs: productionPackageDirs(lock, project), outDir });
  console.log(`third-party-licenses: ${count} packages -> ${outDir}`);
}

if (resolve(fileURLToPath(import.meta.url)) === resolve(argv[1] ?? "")) {
  main();
}
