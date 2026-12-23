import { describe, expect, it } from "vitest";

import { brandName, en, es } from "./strings";
import { createTranslation } from "./translation";

describe("createTranslation", () => {
  it("looks a plain string up in the table it was given", () => {
    expect(createTranslation("es", es, "Muu").t("schedule.viewName")).toBe("Programados");
    expect(createTranslation("en", en, "Muu").t("mailbox.inbox")).toBe(en["mailbox.inbox"]);
  });

  it("supplies the brand to the strings that take it", () => {
    const { t, brand } = createTranslation("en", en, "Acme Mail");
    expect(brand).toBe("Acme Mail");
    expect(t("error.notProvisioned.title")).toBe(
      en["error.notProvisioned.title"](brandName("Acme Mail")),
    );
    expect(t("error.notProvisioned.title")).toContain("Acme Mail");
  });

  it("passes the parameters of a formatting string through", () => {
    expect(createTranslation("es", es, "Muu").format("legal.sourceCommit", "abc123")).toBe(
      "Build abc123",
    );
  });
});
