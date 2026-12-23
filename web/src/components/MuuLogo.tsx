import styles from "./MuuLogo.module.css";

/**
 * Muu's own mark: a cow's face made of patches, with a pink muzzle.
 *
 * The paths are copied verbatim from `docs/assets/brand/` (a test compares
 * them) and must not be edited here. They are inline rather than an `<img>`
 * for two reasons: the ink has to follow the theme, and the login screen
 * should not wait for a request to say whose product it is. `docs/brand.md`
 * holds the rules for using them.
 *
 * The viewBoxes are cropped to the drawing: the files on disk carry the clear
 * space, and in the app the layout around the mark provides it.
 */

interface MuuLogoProps {
  readonly className?: string | undefined;
}

const classes = (...names: readonly (string | undefined)[]): string =>
  names.filter(Boolean).join(" ");

/** The face alone. Decorative: whatever sits beside it does the naming. */
export function MuuSymbol({ className }: MuuLogoProps): React.JSX.Element {
  return (
    <svg
      className={classes(styles.logo, className)}
      viewBox="8 33 240 190"
      aria-hidden="true"
      focusable="false"
      data-muu-mark="symbol"
    >
      <path className={styles.ink} d="M118 33V113A40 40 0 0 1 78 153V113A64 64 0 0 1 8 83A64 64 0 0 1 78 53V33ZM138 33V113A40 40 0 0 0 178 153V113A64 64 0 0 0 248 83A64 64 0 0 0 178 53V33Z" />
      <path className={styles.muzzle} d="M98 163H158A30 30 0 0 1 188 193V193A30 30 0 0 1 158 223H98A30 30 0 0 1 68 193V193A30 30 0 0 1 98 163Z" />
      <path className={styles.nostrils} d="M94 193A9 9 0 1 0 112 193A9 9 0 1 0 94 193ZM144 193A9 9 0 1 0 162 193A9 9 0 1 0 144 193Z" />
    </svg>
  );
}

/** The face and the name on one line. */
export function MuuLockup({ className }: MuuLogoProps): React.JSX.Element {
  return (
    <svg
      className={classes(styles.logo, className)}
      viewBox="0 33 690 190"
      /* Given a box narrower than the drawing, show the face and cut the word,
         instead of shrinking both: that is how the top bar fits a phone. */
      preserveAspectRatio="xMinYMid slice"
      role="img"
      aria-label="Muu"
      focusable="false"
      data-muu-mark="lockup"
    >
      <path className={styles.ink} d="M110 33L110 113A40 40 0 0 1 70 153L70 113A64 64 0 0 1 0 83A64 64 0 0 1 70 53L70 33ZM130 33L130 113A40 40 0 0 0 170 153L170 113A64 64 0 0 0 240 83A64 64 0 0 0 170 53L170 33Z" />
      <path className={styles.muzzle} d="M90 163L150 163A30 30 0 0 1 180 193L180 193A30 30 0 0 1 150 223L90 223A30 30 0 0 1 60 193L60 193A30 30 0 0 1 90 163Z" />
      <path className={styles.nostrils} d="M86 193A9 9 0 1 0 104 193A9 9 0 1 0 86 193ZM136 193A9 9 0 1 0 154 193A9 9 0 1 0 136 193Z" />
      <path className={styles.ink} d="M278 188V68H406A40 40 0 0 1 446 108V188H410V119.0A15.0 15.0 0 0 0 380 119.0V188H344V119.0A15.0 15.0 0 0 0 314 119.0V188ZM466 68H502V137.0A15.0 15.0 0 0 0 532 137.0V68H568V188H506A40 40 0 0 1 466 148ZM588 68H624V137.0A15.0 15.0 0 0 0 654 137.0V68H690V188H628A40 40 0 0 1 588 148Z" />
    </svg>
  );
}

/** The face above the name. */
export function MuuStackedLockup({ className }: MuuLogoProps): React.JSX.Element {
  return (
    <svg
      className={classes(styles.logo, className)}
      viewBox="0 0 240 294"
      role="img"
      aria-label="Muu"
      focusable="false"
      data-muu-mark="stacked"
    >
      <path className={styles.ink} d="M110 0L110 80A40 40 0 0 1 70 120L70 80A64 64 0 0 1 0 50A64 64 0 0 1 70 20L70 0ZM130 0L130 80A40 40 0 0 0 170 120L170 80A64 64 0 0 0 240 50A64 64 0 0 0 170 20L170 0Z" />
      <path className={styles.muzzle} d="M90 130L150 130A30 30 0 0 1 180 160L180 160A30 30 0 0 1 150 190L90 190A30 30 0 0 1 60 160L60 160A30 30 0 0 1 90 130Z" />
      <path className={styles.nostrils} d="M86 160A9 9 0 1 0 104 160A9 9 0 1 0 86 160ZM136 160A9 9 0 1 0 154 160A9 9 0 1 0 136 160Z" />
      <path className={styles.ink} d="M0 293.9L0 224L74.56 224A23.3 23.3 0 0 1 97.86 247.3L97.86 293.9L76.89 293.9L76.89 253.71A8.74 8.74 0 0 0 59.42 253.71L59.42 293.9L38.45 293.9L38.45 253.71A8.74 8.74 0 0 0 20.97 253.71L20.97 293.9ZM109.51 224L130.49 224L130.49 264.19A8.74 8.74 0 0 0 147.96 264.19L147.96 224L168.93 224L168.93 293.9L132.82 293.9A23.3 23.3 0 0 1 109.51 270.6ZM180.58 224L201.55 224L201.55 264.19A8.74 8.74 0 0 0 219.03 264.19L219.03 224L240 224L240 293.9L203.88 293.9A23.3 23.3 0 0 1 180.58 270.6Z" />
    </svg>
  );
}
