import React, { useId } from 'react';

// Aperture blades of the Lumina mark, drawn on a 24×24 grid (circle r=9, hexagon r=3.5).
const BLADES =
  'M12 8.5L20.85 13.61M15.03 10.25L15.03 20.47M15.03 13.75L6.18 18.86M12 15.5L3.15 10.39M8.97 13.75L8.97 3.53M8.97 10.25L17.82 5.14';

interface LogoMarkProps {
  /** Rendered width/height in px. */
  size?: number;
  className?: string;
  title?: string;
}

/** The app icon: aperture with a warm light core on the brand gradient tile. */
export function LogoMark({ size = 32, className = '', title = 'Lumina' }: LogoMarkProps) {
  const uid = useId().replace(/:/g, '');
  const bg = `lm-bg-${uid}`;
  const glow = `lm-glow-${uid}`;
  const core = `lm-core-${uid}`;
  return (
    <svg
      viewBox="0 0 24 24"
      width={size}
      height={size}
      role="img"
      aria-label={title}
      className={`shrink-0 ${className}`}
    >
      <defs>
        <linearGradient id={bg} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#6366F1" />
          <stop offset="0.55" stopColor="#8B5CF6" />
          <stop offset="1" stopColor="#D946EF" />
        </linearGradient>
        <radialGradient id={glow} cx="0.3" cy="0.22" r="0.8">
          <stop offset="0" stopColor="#fff" stopOpacity="0.35" />
          <stop offset="0.6" stopColor="#fff" stopOpacity="0" />
        </radialGradient>
        <radialGradient id={core} cx="0.5" cy="0.5" r="0.5">
          <stop offset="0" stopColor="#FFF7D6" />
          <stop offset="0.55" stopColor="#FDE68A" />
          <stop offset="1" stopColor="#FDE68A" stopOpacity="0" />
        </radialGradient>
      </defs>
      <rect width="24" height="24" rx="5.45" fill={`url(#${bg})`} />
      <rect width="24" height="24" rx="5.45" fill={`url(#${glow})`} />
      <g transform="translate(2.625 2.625) scale(0.78125)">
        <circle cx="12" cy="12" r="2.76" fill={`url(#${core})`} />
        <circle cx="12" cy="12" r="9" fill="none" stroke="#fff" strokeWidth="1.56" />
        <path d={BLADES} fill="none" stroke="#fff" strokeWidth="1.56" strokeLinecap="round" />
      </g>
    </svg>
  );
}

/** Single-colour aperture glyph that follows `currentColor`, for icon-sized UI spots. */
export function LogoGlyph({ size = 20, className = '' }: { size?: number; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" className={`shrink-0 ${className}`}>
      <circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" strokeWidth="2" />
      <path d={BLADES} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}

interface LogoProps {
  size?: number;
  className?: string;
  /** Show the "Lumina" wordmark next to the mark. */
  withText?: boolean;
  textClassName?: string;
}

/** Mark plus optional wordmark. */
export function Logo({ size = 32, className = '', withText = false, textClassName = '' }: LogoProps) {
  if (!withText) return <LogoMark size={size} className={className} />;
  return (
    <span className={`inline-flex items-center gap-2.5 ${className}`}>
      <LogoMark size={size} />
      <span
        className={`font-semibold tracking-tight leading-none text-[15px] text-neutral-900 dark:text-white ${textClassName}`}
      >
        Lumina
      </span>
    </span>
  );
}
