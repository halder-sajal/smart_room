type P = { size?: number };
const svg = (d: React.ReactNode, size = 18, stroke = 2) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={stroke} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    {d}
  </svg>
);

export const IconHome = ({ size }: P) => svg(<path d="M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z" />, size);
export const IconChip = ({ size }: P) => svg(<><rect x="4" y="4" width="16" height="16" rx="3" /><path d="M9 1v3M15 1v3M9 20v3M15 20v3M1 9h3M1 15h3M20 9h3M20 15h3" /></>, size);
export const IconPulse = ({ size }: P) => svg(<path d="M3 12h4l3-8 4 16 3-8h4" />, size);
export const IconGear = ({ size }: P) => svg(<><circle cx="12" cy="12" r="3" /><path d="M12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1" /></>, size);
export const IconBack = ({ size = 16 }: P) => svg(<path d="M15 18l-6-6 6-6" />, size, 2.2);
export const IconDownload = ({ size = 16 }: P) => svg(<path d="M12 3v12M7 10l5 5 5-5M4 21h16" />, size, 2.2);
export const IconCheck = ({ size = 40 }: P) => svg(<path d="M5 12.5l4.5 4.5L19 7.5" />, size, 3);
export const IconRemote = ({ size = 72 }: P) => svg(<><rect x="7" y="2" width="10" height="20" rx="3" /><circle cx="12" cy="7" r="1.6" /><path d="M10 12h4M10 15h4M10 18h4" /></>, size, 1.6);
export const IconSun = ({ size = 18 }: P) => svg(<><circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></>, size);
export const IconMoon = ({ size = 18 }: P) => svg(<path d="M20.5 14.5A8.5 8.5 0 0 1 9.5 3.5a8.5 8.5 0 1 0 11 11z" />, size);
export const IconPlus = ({ size = 16 }: P) => svg(<path d="M12 5v14M5 12h14" />, size, 2.2);

export const effectIcon: Record<string, string> = {
  cools: "M12 2v20M4.9 7l14.2 10M19.1 7L4.9 17",
  circulates: "M12 12m-2 0a2 2 0 1 0 4 0a2 2 0 1 0-4 0M12 10c0-4 2-7 5-7 0 3-2 6-5 7M14 12c4 0 7 2 7 5-3 0-6-2-7-5M12 14c0 4-2 7-5 7 0-3 2-6 5-7M10 12c-4 0-7-2-7-5 3 0 6 2 7 5",
  heats: "M12 3c3 4 5 6 5 10a5 5 0 0 1-10 0c0-2 1-3 2-4 0 2 1 3 2 3 0-3-1-6 1-9",
  none: "M7 11V6a2 2 0 0 1 4 0v5M11 10V4a2 2 0 0 1 4 0v6M15 10V6a2 2 0 0 1 4 0v8a7 7 0 0 1-14 0v-2a2 2 0 0 1 2-2",
};
export const IconPath = ({ d, size = 20 }: { d: string; size?: number }) => svg(<path d={d} />, size, 2.1);

export function Logo() {
  return (
    <svg width="26" height="26" viewBox="0 0 26 26" aria-hidden="true">
      <circle cx="13" cy="13" r="11" fill="none" stroke="var(--ink)" strokeWidth="2" />
      <path d="M6 15h14" stroke="var(--blue)" strokeWidth="2.5" strokeLinecap="round" />
      <circle cx="16" cy="15" r="3" fill="var(--blue)" />
    </svg>
  );
}
