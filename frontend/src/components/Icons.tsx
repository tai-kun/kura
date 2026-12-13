import type { JSX } from "@solidjs/web";

interface IconProps {
  size?: number;
  class?: string;
}

function makeIcon(paths: () => JSX.Element, defaultSize = 16, strokeWidth = 1.5) {
  return function Icon(props: IconProps) {
    return (
      <svg
        width={props.size ?? defaultSize}
        height={props.size ?? defaultSize}
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width={strokeWidth}
        stroke-linecap="round"
        stroke-linejoin="round"
        class={props.class}
        aria-hidden="true"
      >
        {paths()}
      </svg>
    );
  };
}

export const KuraMarkIcon = makeIcon(
  () => (
    <>
      <rect x="3" y="4" width="18" height="16" rx="3" />
      <path d="M3 10h18M9 10v10M15 10v10" />
      <circle cx="12" cy="7" r="1" fill="currentColor" stroke="none" />
    </>
  ),
  18,
  1.75,
);

export const DashboardIcon = makeIcon(() => (
  <>
    <rect x="3" y="3" width="7" height="9" rx="1.5" />
    <rect x="14" y="3" width="7" height="5" rx="1.5" />
    <rect x="14" y="12" width="7" height="9" rx="1.5" />
    <rect x="3" y="16" width="7" height="5" rx="1.5" />
  </>
));

export const RestoreIcon = makeIcon(() => (
  <path d="M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5M12 7v5l3 2" />
));

export const ProfilesIcon = makeIcon(() => (
  <path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.93a2 2 0 0 1-1.66-.9l-.82-1.2A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z" />
));

export const DiagnosticsIcon = makeIcon(() => <path d="M22 12h-4l-3 9L9 3l-3 9H2" />);
export const PlayIcon = makeIcon(() => <polygon points="7 4 19 12 7 20 7 4" />);
export const PlusIcon = makeIcon(() => <path d="M12 5v14M5 12h14" />);
export const ChevronIcon = makeIcon(() => <path d="m6 9 6 6 6-6" />);
export const ChevronLeftIcon = makeIcon(() => <path d="m15 18-6-6 6-6" />);
export const ChevronRightIcon = makeIcon(() => <path d="m9 6 6 6-6 6" />);
export const ArrowDownIcon = makeIcon(() => <path d="M12 5v14m-6-6 6 6 6-6" />, 13, 1.75);
export const ArrowUpIcon = makeIcon(() => <path d="M12 19V5m-6 6 6-6 6 6" />, 13, 1.75);
export const CheckIcon = makeIcon(() => <path d="m5 12 4.5 4.5L19 7" />, 14, 1.75);
export const MinusIcon = makeIcon(() => <path d="M5 12h14" />, 14, 1.75);

export const LinkIcon = makeIcon(() => (
  <>
    <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
    <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
  </>
));

export const EmptyBoxIcon = makeIcon(
  () => (
    <>
      <path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z" />
      <path d="m3.3 7 8.7 5 8.7-5M12 22V12" />
    </>
  ),
  32,
);

export const HelpCircleIcon = makeIcon(() => (
  <>
    <circle cx="12" cy="12" r="9" />
    <path d="M9.5 9.25a2.5 2.5 0 0 1 4.8.9c0 1.65-2.3 2.1-2.3 3.35" />
    <circle cx="12" cy="17" r="0.75" fill="currentColor" stroke="none" />
  </>
));

export const KeyIcon = makeIcon(() => (
  <>
    <circle cx="7.5" cy="15.5" r="4.5" />
    <path d="m11 12 9-9m-2 2 3 3m-6 0 2 2" />
  </>
));

export const SlidersIcon = makeIcon(() => (
  <>
    <path d="M4 6h16M4 12h16M4 18h16" />
    <circle cx="9" cy="6" r="2" fill="var(--surface)" />
    <circle cx="15" cy="12" r="2" fill="var(--surface)" />
    <circle cx="10" cy="18" r="2" fill="var(--surface)" />
  </>
));

export const CopyIcon = makeIcon(() => (
  <>
    <rect x="9" y="9" width="12" height="12" rx="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </>
));

export const EyeIcon = makeIcon(() => (
  <>
    <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z" />
    <circle cx="12" cy="12" r="3" />
  </>
));

export const EyeOffIcon = makeIcon(() => (
  <>
    <path d="M17.94 17.94A10.94 10.94 0 0 1 12 19c-6.5 0-10-7-10-7a21.8 21.8 0 0 1 5.06-5.94" />
    <path d="M9.9 4.24A10.94 10.94 0 0 1 12 4c6.5 0 10 7 10 7a21.8 21.8 0 0 1-2.16 3.19" />
    <path d="M14.12 14.12a3 3 0 1 1-4.24-4.24M1 1l22 22" />
  </>
));

export const BellIcon = makeIcon(
  () => (
    <>
      <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" />
      <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" />
    </>
  ),
  14,
  1.65,
);

export const CheckCircleIcon = makeIcon(
  () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="m9 12 2 2 4-4" />
    </>
  ),
  16,
  1.75,
);

export const InfoCircleIcon = makeIcon(
  () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 16v-4" />
      <circle cx="12" cy="8" r="0.75" fill="currentColor" stroke="none" />
    </>
  ),
  16,
  1.75,
);

export const AlertTriangleIcon = makeIcon(
  () => (
    <>
      <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z" />
      <path d="M12 9v4" />
      <circle cx="12" cy="17" r="0.75" fill="currentColor" stroke="none" />
    </>
  ),
  16,
  1.75,
);

export const XCircleIcon = makeIcon(
  () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="m15 9-6 6M9 9l6 6" />
    </>
  ),
  16,
  1.75,
);

export const XIcon = makeIcon(() => <path d="M18 6 6 18M6 6l12 12" />, 14, 1.75);

export function SpinnerIcon(props: IconProps) {
  return (
    <svg
      width={props.size ?? 16}
      height={props.size ?? 16}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width={2}
      stroke-linecap="round"
      stroke-linejoin="round"
      class={props.class ? `kura-spinner ${props.class}` : "kura-spinner"}
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" opacity="0.25" />
      <path d="M21 12a9 9 0 0 0-9-9" />
    </svg>
  );
}

export const SunIcon = makeIcon(
  () => (
    <>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </>
  ),
  16,
  1.65,
);

export const MoonIcon = makeIcon(() => <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />, 16, 1.65);

export const MonitorIcon = makeIcon(
  () => (
    <>
      <rect x="2" y="3" width="20" height="14" rx="2" />
      <path d="M8 21h8M12 17v4" />
    </>
  ),
  16,
  1.65,
);

export const GlobeIcon = makeIcon(
  () => (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" />
    </>
  ),
  16,
  1.65,
);

export function GitHubIcon(props: IconProps) {
  return (
    <svg
      width={props.size ?? 16}
      height={props.size ?? 16}
      viewBox="0 0 24 24"
      fill="currentColor"
      class={props.class}
      aria-hidden="true"
    >
      <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z" />
    </svg>
  );
}

export const BookOpenIcon = makeIcon(() => (
  <>
    <path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z" />
    <path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z" />
  </>
));

export const ExternalLinkIcon = makeIcon(
  () => (
    <>
      <path d="M15 3h6v6" />
      <path d="M10 14 21 3" />
      <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
    </>
  ),
  12,
  1.75,
);
