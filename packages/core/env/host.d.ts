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
