/**
 * The settings gear: Material Symbols "settings" geometry, wherever settings
 * are offered.
 *
 * GENERATED, not drawn: sixteen vertices, one every 22.5°, alternating between
 * an outer radius of 8 and an inner radius of 6.1, so eight identical teeth by
 * construction. The one drawn by hand before it had uneven teeth and a hub off
 * centre, and at 18px read as a smudge. `TopBar.test.tsx` measures the path
 * rather than trusting it. `strokeLinejoin="round"` is what turns the polygon
 * into Material's rounded teeth, and `strokeWidth` matches the bar's other
 * icons: a lighter gear is the kind of difference nobody reports and everybody
 * sees.
 */
export function GearIcon({ className }: { readonly className?: string | undefined }): React.JSX.Element {
  return (
    <svg className={className} viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
      <path d="M10 2L12.33 4.36L15.66 4.34L15.64 7.67L18 10L15.64 12.33L15.66 15.66L12.33 15.64L10 18L7.67 15.64L4.34 15.66L4.36 12.33L2 10L4.36 7.67L4.34 4.34L7.67 4.36Z" />
      {/* The hub, concentric with the ring. */}
      <circle cx="10" cy="10" r="2.7" />
    </svg>
  );
}
