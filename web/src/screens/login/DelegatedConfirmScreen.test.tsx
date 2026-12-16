import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { AuthProvider } from "../../auth/AuthProvider";
import { BrandingProvider } from "../../branding/BrandingProvider";
import { I18nProvider } from "../../i18n/I18nProvider";
import { DelegatedConfirmScreen } from "./DelegatedConfirmScreen";

/**
 * The delegated-link confirmation (AUTH-9). The provider half — nothing is
 * adopted until the user chooses, declining revokes the link's session — is
 * pinned in AuthProvider.delegated.test.tsx; this pins what the user reads.
 */

function renderScreen(locale: "en" | "es"): void {
  render(
    <I18nProvider locale={locale}>
      <BrandingProvider>
        <AuthProvider skipRestore>
          <DelegatedConfirmScreen address="expo@eventos.example.test" current="diego@example.test" />
        </AuthProvider>
      </BrandingProvider>
    </I18nProvider>,
  );
}

describe("the delegated-link confirmation", () => {
  it.each(["en", "es"] as const)("names both mailboxes, on the buttons too (%s)", (locale) => {
    renderScreen(locale);
    const buttons = screen.getAllByRole("button");
    expect(buttons).toHaveLength(2);
    // The primary action names the mailbox that will open; the other, the
    // one that stays — so neither can be pressed without reading it.
    expect(buttons[0]?.textContent).toContain("expo@eventos.example.test");
    expect(buttons[1]?.textContent).toContain("diego@example.test");
    const body = document.querySelector("header p")?.textContent ?? "";
    expect(body).toContain("expo@eventos.example.test");
    expect(body).toContain("diego@example.test");
  });

  it("offers no password field", () => {
    renderScreen("es");
    expect(document.querySelector('input[type="password"]')).toBeNull();
  });
});
