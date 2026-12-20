import type { ReactNode } from "react";
import { EYE_PATH, EYE_TRANSFORM, HEX_PATH } from "../lib/theme";

/** Small stroke icons (24×24 grid), sized by the size prop and coloured by currentColor. */
function Icon({ size = 16, children, fill = false }: { size?: number; children: ReactNode; fill?: boolean }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill={fill ? "currentColor" : "none"}
      stroke={fill ? "none" : "currentColor"}
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className="shrink-0"
    >
      {children}
    </svg>
  );
}

type P = { size?: number };

export const PlayIcon = ({ size }: P) => (
  <Icon size={size} fill>
    <path d="M7 4.5v15a.5.5 0 0 0 .77.42l11.5-7.5a.5.5 0 0 0 0-.84L7.77 4.08A.5.5 0 0 0 7 4.5z" />
  </Icon>
);
export const CloseIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M6 6l12 12M18 6L6 18" />
  </Icon>
);
export const PopOutIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />
  </Icon>
);
export const MinimizeIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M5 19h14" />
  </Icon>
);
export const RestoreIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M6 15l6-6 6 6" />
  </Icon>
);
export const ShrinkIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="5" width="18" height="14" rx="2" />
    <rect x="12" y="11" width="6" height="5" rx="1" />
  </Icon>
);
export const GrowIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="5" width="18" height="14" rx="2" />
    <path d="M14 9h3v3M10 15H7v-3" />
  </Icon>
);
export const FullscreenIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />
  </Icon>
);
export const ExitFullscreenIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" />
  </Icon>
);
export const ChevronIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M6 9l6 6 6-6" />
  </Icon>
);
export const SearchIcon = ({ size }: P) => (
  <Icon size={size}>
    <circle cx="11" cy="11" r="7" />
    <path d="M20 20l-3.5-3.5" />
  </Icon>
);
export const MenuIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M4 6h16M4 12h16M4 18h16" />
  </Icon>
);
export const LogoutIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3M10 17l-5-5 5-5M5 12h11" />
  </Icon>
);

/* Sidebar section icons. */
export const TvIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="6" width="18" height="12" rx="2" />
    <path d="M8 21h8M9 3l3 3 3-3" />
  </Icon>
);
export const ListIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01" />
  </Icon>
);
export const SourceIcon = ({ size }: P) => (
  <Icon size={size}>
    <ellipse cx="12" cy="6" rx="8" ry="3" />
    <path d="M4 6v6c0 1.66 3.58 3 8 3s8-1.34 8-3V6M4 12v6c0 1.66 3.58 3 8 3s8-1.34 8-3v-6" />
  </Icon>
);
export const GearIcon = ({ size }: P) => (
  <Icon size={size}>
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.6 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.6a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
  </Icon>
);
export const EyeLogo = ({ size = 18 }: P) => (
  <Icon size={size}>
    <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" />
    <circle cx="12" cy="12" r="3" />
  </Icon>
);
export const PlusIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M12 5v14M5 12h14" />
  </Icon>
);
export const SwitchIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M4 8h13l-3-3M20 16H7l3 3" />
  </Icon>
);
export const PrevIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M15 6l-6 6 6 6" />
  </Icon>
);
export const NextIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M9 6l6 6-6 6" />
  </Icon>
);
export const SoundIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M4 10v4h4l5 4V6L8 10H4zM16.5 9a4 4 0 0 1 0 6M19 6.5a7.5 7.5 0 0 1 0 11" />
  </Icon>
);
export const GridIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="4" width="8" height="7" rx="1" />
    <rect x="13" y="4" width="8" height="7" rx="1" />
    <rect x="3" y="13" width="8" height="7" rx="1" />
    <rect x="13" y="13" width="8" height="7" rx="1" />
  </Icon>
);
export const CastIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M2 8V6a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-6M2 12a8 8 0 0 1 8 8M2 16a4 4 0 0 1 4 4M2 20h.01" />
  </Icon>
);
export const AirPlayIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M5 17H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-1M12 15l5 6H7l5-6z" />
  </Icon>
);

/* Account menu and device icons. */
export const UserIcon = ({ size }: P) => (
  <Icon size={size}>
    <circle cx="12" cy="8" r="4" />
    <path d="M4 21a8 8 0 0 1 16 0" />
  </Icon>
);
export const ShieldIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M12 3l8 3v6c0 4.5-3.4 8.3-8 9-4.6-.7-8-4.5-8-9V6l8-3z" />
    <path d="M9 12l2 2 4-4" />
  </Icon>
);
export const ActivityIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M3 12h4l3-8 4 16 3-8h4" />
  </Icon>
);
export const MonitorIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="4" width="18" height="12" rx="2" />
    <path d="M8 20h8M12 16v4" />
  </Icon>
);
export const PhoneIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="7" y="2" width="10" height="20" rx="2" />
    <path d="M11 18h2" />
  </Icon>
);
export const AppIcon = ({ size }: P) => (
  <Icon size={size}>
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
  </Icon>
);
export const MoreIcon = ({ size }: P) => (
  <Icon size={size} fill>
    <circle cx="5" cy="12" r="2" />
    <circle cx="12" cy="12" r="2" />
    <circle cx="19" cy="12" r="2" />
  </Icon>
);
export const BackIcon = ({ size }: P) => (
  <Icon size={size}>
    <path d="M19 12H5M11 6l-6 6 6 6" />
  </Icon>
);

/** The Riskwatch logo: the eye in a hexagon (after Havron's H), in the theme's accent. */
export const HexLogo = ({ size = 32 }: P) => (
  <svg width={(size * 104) / 120} height={size} viewBox="0 0 104 120" aria-hidden="true" className="shrink-0">
    <path d={HEX_PATH} className="fill-accent stroke-accent" strokeWidth="8" strokeLinejoin="round" />
    <g transform={EYE_TRANSFORM} fill="none" className="stroke-on-accent" strokeWidth="3.3" strokeLinejoin="round">
      <path d={EYE_PATH} />
      <circle cx="12" cy="12" r="3.3" className="fill-on-accent" stroke="none" />
    </g>
  </svg>
);

/** "RISKWATCH" set like Havron's wordmark: Oxanium Bold, all caps, 0.05 em apart, never in the accent colour. */
export const Wordmark = ({ className = "text-lg" }: { className?: string }) => (
  <span className={`font-display font-bold tracking-[0.05em] text-strong uppercase ${className}`}>Riskwatch</span>
);
