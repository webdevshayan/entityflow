// Pika icons (https://pikaicons.com — free set, stroke variant) rendered as
// same-origin inline SVG so production CSP (`style-src 'self' 'unsafe-inline';
// font-src 'self' data:`) needs no third-party exemptions and no remote icon
// font request. The glyphs are copied into `components/pika/` by the Pikaicons
// CLI (`npx pikaicons add … --dir components/pika`; choices saved in
// `pikaicons.json`). This facade keeps the call sites' name-based `<Icon name>`
// API — including dynamic toggles like visibility/eye-off — while every glyph
// comes from Pika. Free-set stand-ins: `group` -> user circle, `join_full` ->
// chain link (merge), `progress_activity` -> refresh (spun via `animate-spin`
// at the call site).

import type { ComponentType, SVGProps } from 'react';
import {
  AlertCircleIcon,
  AlertTriangleIcon,
  ArrowLeftIcon,
  ArrowUpIcon,
  CheckTickCircleIcon,
  ChevronDownIcon,
  EyeOffIcon,
  EyeOnIcon,
  FolderIcon,
  HeadphonesIcon,
  LinkChainHorizontalIcon,
  MenuIcon,
  MultipleCrossCancelIcon,
  PlusIcon,
  RefreshIcon,
  SearchIcon,
  Settings01Icon,
  UploadUpIcon,
  UserCircleIcon,
} from '@/components/pika';

const glyphs = {
  add: PlusIcon,
  arrow_back: ArrowLeftIcon,
  arrow_upward: ArrowUpIcon,
  check_circle: CheckTickCircleIcon,
  close: MultipleCrossCancelIcon,
  error: AlertCircleIcon,
  expand_more: ChevronDownIcon,
  folder: FolderIcon,
  group: UserCircleIcon,
  join_full: LinkChainHorizontalIcon,
  menu: MenuIcon,
  progress_activity: RefreshIcon,
  refresh: RefreshIcon,
  search: SearchIcon,
  settings: Settings01Icon,
  support_agent: HeadphonesIcon,
  upload_file: UploadUpIcon,
  visibility: EyeOnIcon,
  visibility_off: EyeOffIcon,
  warning: AlertTriangleIcon,
} satisfies Record<string, ComponentType<SVGProps<SVGSVGElement>>>;

export type IconName = keyof typeof glyphs;

type IconProps = { name: IconName; className?: string } & Omit<SVGProps<SVGSVGElement>, 'name'>;

/**
 * Renders one Pika stroke glyph. The components fill with none and stroke with
 * currentColor, so the existing text-* tone classes keep working; call sites
 * size via w-/h- utilities, which override the 24x24 default box.
 */
export function Icon({ name, className, ...rest }: IconProps) {
  const Glyph = glyphs[name];
  return <Glyph aria-hidden="true" focusable="false" className={className} {...rest} />;
}
