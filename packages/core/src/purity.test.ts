import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";

import ts from "typescript";
import { describe, expect, it } from "vitest";

/**
 * "Browser-free", enforced.
 *
 * tsconfig.src.json already refuses a browser global, because it has no DOM
 * library: `document` does not compile. This test covers what a type-checker
 * lets through:
 *
 *   - an import that leaves the package (web/, or any npm package: the package
 *     has no runtime dependencies);
 *   - a global reached through a cast or an ambient `declare`, or added to
 *     env/host.d.ts without a decision.
 *
 * Tests, and the fixtures under testing/, are exempt: they run in Node and may
 * use it.
 */

const srcRoot = dirname(fileURLToPath(import.meta.url));
const packageRoot = dirname(srcRoot);

function sourceFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) return full === join(srcRoot, "testing") ? [] : sourceFiles(full);
    return entry.name.endsWith(".ts") && !entry.name.endsWith(".test.ts") ? [full] : [];
  });
}

const parse = (name: string, text: string): ts.SourceFile =>
  ts.createSourceFile(name, text, ts.ScriptTarget.ES2022, true);

/** Every module specifier in a file: static, re-export, dynamic and type imports. */
function specifiers(file: ts.SourceFile): string[] {
  const found: string[] = [];
  const visit = (node: ts.Node): void => {
    if (
      (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) &&
      node.moduleSpecifier !== undefined &&
      ts.isStringLiteral(node.moduleSpecifier)
    ) {
      found.push(node.moduleSpecifier.text);
    } else if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
      found.push(node.arguments[0]?.getText(file) ?? "");
    } else if (ts.isImportTypeNode(node)) {
      found.push(node.argument.getText(file).slice(1, -1));
    }
    ts.forEachChild(node, visit);
  };
  visit(file);
  return found;
}

/** Whether an identifier names a member or a key rather than a variable. */
function isMemberName(node: ts.Identifier): boolean {
  const parent = node.parent;
  return (
    (ts.isPropertyAccessExpression(parent) && parent.name === node) ||
    (ts.isPropertyAssignment(parent) && parent.name === node) ||
    (ts.isQualifiedName(parent) && parent.right === node) ||
    ((ts.isPropertySignature(parent) ||
      ts.isPropertyDeclaration(parent) ||
      ts.isMethodSignature(parent) ||
      ts.isMethodDeclaration(parent)) &&
      parent.name === node)
  );
}

/**
 * Names no module here may refer to, in any position, cast or not. `window` is
 * absent on purpose: it is an ordinary parameter name in this code (a window of
 * messages), and the compiler refuses the global.
 */
const BROWSER_ONLY = new Set([
  "document",
  "navigator",
  "localStorage",
  "sessionStorage",
  "indexedDB",
  "caches",
  "DOMParser",
  "XMLSerializer",
  "XMLHttpRequest",
  "EventSource",
  "FileReader",
  "File",
  "HTMLElement",
  "Element",
  "Document",
  "MessageEvent",
  "KeyboardEvent",
  "DOMException",
  "Notification",
  "matchMedia",
  "requestAnimationFrame",
  "process",
  "require",
  "Buffer",
]);

function browserNames(file: ts.SourceFile): string[] {
  const found: string[] = [];
  const visit = (node: ts.Node): void => {
    if (ts.isIdentifier(node) && BROWSER_ONLY.has(node.text) && !isMemberName(node)) {
      found.push(node.text);
    }
    // globalThis.x and globalThis["x"]: the declared globals are used by name.
    if (
      (ts.isPropertyAccessExpression(node) || ts.isElementAccessExpression(node)) &&
      node.expression.getText(file).includes("globalThis") &&
      !/^globalThis\.fetch(\.bind)?$/.test(node.getText(file))
    ) {
      found.push(node.getText(file));
    }
    // An ambient declaration claims a global exists. A `unique symbol` is the
    // exception: it is a type tag, and nothing at run time.
    if (node.kind === ts.SyntaxKind.DeclareKeyword && !/:\s*unique symbol;$/.test(node.parent.getText(file))) {
      found.push("declare");
    }
    ts.forEachChild(node, visit);
  };
  visit(file);
  return found;
}

const files = sourceFiles(srcRoot).map((path) => {
  const id = relative(srcRoot, path).split(sep).join("/");
  return { id, path, source: parse(id, readFileSync(path, "utf8")) };
});

describe("@muu/core stays browser-free", () => {
  it("finds the package's own sources", () => {
    expect(files.length).toBeGreaterThan(0);
  });

  it("imports nothing from outside the package", () => {
    const violations = files.flatMap(({ id, path, source }) =>
      specifiers(source)
        .filter((specifier) => {
          if (!specifier.startsWith(".")) return true;
          return relative(srcRoot, join(dirname(path), specifier)).startsWith("..");
        })
        .map((specifier) => `${id} imports ${specifier}`),
    );
    expect(violations).toEqual([]);
  });

  it("names no browser or Node global", () => {
    const violations = files.flatMap(({ id, source }) =>
      browserNames(source).map((name) => `${id} uses ${name}`),
    );
    expect(violations).toEqual([]);
  });

  it("has no runtime dependencies", () => {
    const manifest = JSON.parse(readFileSync(join(packageRoot, "package.json"), "utf8")) as Record<
      string,
      unknown
    >;
    expect(manifest.dependencies).toBeUndefined();
    expect(manifest.peerDependencies).toBeUndefined();
    expect(manifest.optionalDependencies).toBeUndefined();
  });

  it("type-checks without the DOM library or ambient types", () => {
    const { config } = ts.readConfigFile(join(packageRoot, "tsconfig.src.json"), (path) =>
      readFileSync(path, "utf8"),
    ) as { config: { compilerOptions: { lib: string[]; types: string[] } } };
    expect(config.compilerOptions.lib).toEqual(["ES2022"]);
    expect(config.compilerOptions.types).toEqual([]);
  });

  it("declares exactly the host globals the README documents", () => {
    const host = parse("host.d.ts", readFileSync(join(packageRoot, "env/host.d.ts"), "utf8"));
    const declared = host.statements
      .flatMap((statement) => {
        if (ts.isVariableStatement(statement)) {
          return statement.declarationList.declarations.map((d) => d.name.getText(host));
        }
        return ts.isFunctionDeclaration(statement) || ts.isInterfaceDeclaration(statement)
          ? [statement.name?.text ?? ""]
          : [];
      })
      .sort();
    const readme = readFileSync(join(packageRoot, "README.md"), "utf8");
    const section = readme.slice(readme.indexOf("## What the runtime must provide"));
    const documented = [...section.matchAll(/^\| `(\w+)` \|/gm)].map((row) => row[1]).sort();
    expect([...new Set(declared)]).toEqual(documented);
    expect(documented).toContain("fetch");
  });

  it("detects a violation when one is introduced", () => {
    // The guard guarding the guard: a walker that finds nothing passes forever.
    const bad = parse(
      "bad.ts",
      `import x from "react"; export * from "../../../web/src/a";
       const a = (globalThis as any).localStorage; const b = document.title;
       declare const c: string; const d = import("y"); type E = import("z").Z;`,
    );
    expect(specifiers(bad)).toEqual(["react", "../../../web/src/a", '"y"', "z"]);
    expect(browserNames(bad)).toEqual(["(globalThis as any).localStorage", "document", "declare"]);
  });
});
