import { useAuth } from "../../auth/AuthProvider";
import { useBranding } from "../../branding/BrandingProvider";
import { useTranslation } from "../../i18n/I18nProvider";
import { BrandMark } from "../../components/BrandMark";
import { LegalFooter } from "../../components/LegalFooter";
import styles from "./LoginScreen.module.css";

/**
 * Asks before a delegated link replaces the mailbox this tab is signed in to
 * (security audit 2026-12-15, AUTH-9).
 *
 * A delegated link opens whatever mailbox its SENDER chose. Without this
 * screen, a link landing in a tab signed in to another mailbox swapped it
 * silently — the brand is the same, so nothing on screen says that the
 * mailbox changed — and whatever the user then wrote went into the sender's
 * mailbox. Both addresses are named, and the primary action names the one
 * that will open, so the choice cannot be made without reading it.
 *
 * Only the replacement case asks. A link opened in a tab with no session, or
 * with the same mailbox, goes straight in: that is the portal's normal flow,
 * and the one this screen must not slow down.
 *
 * Same chrome as the login and dead-link screens: the third face of the same
 * door.
 */

export interface DelegatedConfirmScreenProps {
  /** The mailbox the link opens. */
  readonly address: string;
  /** The mailbox the tab holds now. */
  readonly current: string;
}

export function DelegatedConfirmScreen({
  address,
  current,
}: DelegatedConfirmScreenProps): React.JSX.Element {
  const { t, format } = useTranslation();
  const branding = useBranding();
  const { confirmDelegated, declineDelegated } = useAuth();

  return (
    <div className={styles.layout}>
      <main className={styles.formSide} id="main">
        <div className={styles.formCard}>
          <div className={styles.compactBrand}>
            <BrandMark branding={branding} size="sm" />
          </div>

          <header className={styles.header}>
            <h1 className={styles.heading}>{t("delegated.switch.title")}</h1>
            <p className={styles.subheading}>
              {format("delegated.switch.body", address, current)}
            </p>
          </header>

          <div>
            <button type="button" className={styles.submit} onClick={confirmDelegated}>
              {format("delegated.switch.open", address)}
            </button>
            <button type="button" className={styles.secondary} onClick={declineDelegated}>
              {format("delegated.switch.keep", current)}
            </button>
          </div>

          <LegalFooter placement="login" />
        </div>
      </main>
    </div>
  );
}
