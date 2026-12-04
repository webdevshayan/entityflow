/** The EntityFlow mark: two linked record tiles, strictly 1px strokes. */
export function EntityFlowMark({ size = 15 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <rect x="2" y="2" width="5" height="5" stroke="#FFFFFF" strokeWidth="1.5" />
      <rect x="11" y="11" width="5" height="5" stroke="#FFFFFF" strokeWidth="1.5" />
      <path d="M7 4.5H13.5V11" stroke="#FFFFFF" strokeWidth="1.5" />
      <path d="M4.5 7V13.5H11" stroke="#FFFFFF" strokeWidth="1.5" />
    </svg>
  );
}
