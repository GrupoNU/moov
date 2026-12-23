import { useEffect, useRef, type ReactNode } from "react";

import { useTranslation } from "../../i18n/I18nProvider";
import { useBackToClose } from "../../router/overlayEntry";
import { GearIcon } from "./GearIcon";
import styles from "./NavDrawer.module.css";

/**
 * The sidebar as a drawer over the list: the phone's folder menu (mobile
 * canon 08 §3.3).
 *
 * It holds whatever it is given and knows nothing about folders, so the shell
 * hands it the SAME sidebar the desktop shows as a rail.
 *
 * A `<dialog>` opened with `showModal()`, like the app's other modals: the
 * page behind is inert, focus cannot leave, and it sits in the top layer. It
 * stays mounted while closed so the menu button's `aria-controls` always names
 * an element that exists.
 */
export interface NavDrawerProps {
  readonly id: string;
  readonly isOpen: boolean;
  readonly onClose: () => void;
  /** What identifies the account, beside the close button. */
  readonly header: ReactNode;
  readonly onOpenSettings: () => void;
  readonly settingsOpen: boolean;
  readonly children: ReactNode;
}

export function NavDrawer({
  id,
  isOpen,
  onClose,
  header,
  onOpenSettings,
  settingsOpen,
  children,
}: NavDrawerProps): React.JSX.Element {
  const { t } = useTranslation();
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);

  useBackToClose(isOpen, onClose);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (dialog === null) return;
    if (isOpen && !dialog.open) {
      returnFocusRef.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;
      dialog.showModal();
      // Start where the user is, not at the close button: it also brings a
      // folder far down a long list into view.
      dialog.querySelector<HTMLElement>('[aria-current="page"]')?.focus();
    } else if (!isOpen) {
      dialog.close();
      returnFocusRef.current?.focus();
      returnFocusRef.current = null;
    }
  }, [isOpen]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (dialog === null) return undefined;
    const onCancel = (event: Event): void => {
      event.preventDefault();
      onClose();
    };
    // `::backdrop` has no element of its own; a press on it targets the dialog.
    const onClick = (event: MouseEvent): void => {
      if (event.target === dialog) onClose();
    };
    dialog.addEventListener("cancel", onCancel);
    // Chrome may close a dialog without asking first (Android's Back when the
    // page has had no recent tap). The state has to follow it.
    dialog.addEventListener("close", onClose);
    dialog.addEventListener("click", onClick);
    return () => {
      dialog.removeEventListener("cancel", onCancel);
      dialog.removeEventListener("close", onClose);
      dialog.removeEventListener("click", onClick);
    };
  }, [onClose]);

  return (
    <dialog ref={dialogRef} id={id} className={styles.drawer} aria-label={t("shell.mailboxes")}>
      <div className={styles.panel}>
        <div className={styles.header}>
          <div className={styles.account}>{header}</div>
          <button
            type="button"
            className={styles.close}
            onClick={onClose}
            aria-label={t("shell.closeMenu")}
            title={t("shell.closeMenu")}
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" aria-hidden="true" focusable="false">
              <path d="M5.5 5.5l9 9M14.5 5.5l-9 9" />
            </svg>
          </button>
        </div>
        <div className={styles.content}>{children}</div>
        {/* Below the scroll, so it is in sight however many folders there are. */}
        <button
          type="button"
          className={styles.settings}
          onClick={onOpenSettings}
          aria-current={settingsOpen ? "page" : undefined}
        >
          <GearIcon />
          {t("shell.settings")}
        </button>
      </div>
    </dialog>
  );
}
