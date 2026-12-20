import {
  Archive,
  ArchiveRestore,
  ArrowRight,
  Bell,
  CalendarClock,
  CalendarDays,
  Check,
  ChevronUp,
  CircleCheck,
  CircleX,
  ClipboardList,
  Copy,
  Cpu,
  Download,
  File,
  FilePlus,
  Flame,
  Folder,
  FolderInput,
  FolderPlus,
  HardDrive,
  Globe,
  KeyRound,
  LayoutDashboard,
  Link,
  ListTodo,
  LoaderCircle,
  LogOut,
  Mail,
  MailOpen,
  MemoryStick,
  Menu,
  MonitorSmartphone,
  MoreHorizontal,
  Hash,
  Play,
  Plus,
  Pin,
  PinOff,
  Puzzle,
  RotateCcw,
  Search,
  Send,
  Server,
  ShieldCheck,
  Square,
  SquarePen,
  SquareX,
  Table,
  Terminal,
  Trash2,
  TriangleAlert,
  Upload,
  Users,
  UserRound,
  X,
  Zap,
  type LucideIcon,
} from "lucide-react";
import type { NavigationIcon as IconName } from "../../routing/navigation";

type NavigationIconName =
  | IconName
  | "logout"
  | "mail"
  | "mail-open"
  | "plus"
  | "menu"
  | "more"
  | "chevron"
  | "close"
  | "check"
  | "key"
  | "devices"
  | "profile"
  | "link"
  | "loading"
  | "download"
  | "compress"
  | "checksum"
  | "extract"
  | "restore"
  | "copy"
  | "rename"
  | "pin"
  | "unpin"
  | "permissions"
  | "delete"
  | "warning"
  | "table"
  | "arrow-right"
  | "terminal"
  | "play"
  | "stop"
  | "restart"
  | "kill"
  | "folder"
  | "upload"
  | "file-plus"
  | "file"
  | "folder-plus"
  | "move"
  | "send"
  | "cpu"
  | "memory"
  | "disk"
  | "search"
  | "calendar"
  | "check-circle"
  | "x-circle";

const icons: Record<NavigationIconName, LucideIcon> = {
  pin: Pin,
  unpin: PinOff,
  menu: Menu,
  more: MoreHorizontal,
  move: FolderInput,
  upload: Upload,
  "file-plus": FilePlus,
  "folder-plus": FolderPlus,
  folder: Folder,
  file: File,
  restart: RotateCcw,
  kill: SquareX,
  send: Send,
  check: Check,
  close: X,
  "check-circle": CircleCheck,
  "x-circle": CircleX,
  search: Search,
  calendar: CalendarDays,
  cpu: Cpu,
  memory: MemoryStick,
  disk: HardDrive,
  play: Play,
  stop: Square,
  "arrow-right": ArrowRight,
  terminal: Terminal,
  backups: Archive,
  download: Download,
  compress: Archive,
  checksum: Hash,
  extract: ArchiveRestore,
  restore: ArchiveRestore,
  copy: Copy,
  rename: SquarePen,
  permissions: ShieldCheck,
  delete: Trash2,
  loading: LoaderCircle,
  warning: TriangleAlert,
  table: Table,
  logout: LogOut,
  mail: Mail,
  "mail-open": MailOpen,
  plus: Plus,
  chevron: ChevronUp,
  key: KeyRound,
  devices: MonitorSmartphone,
  profile: UserRound,
  link: Link,
  notifications: Bell,
  audit: ClipboardList,
  statusPages: Globe,
  plugins: Puzzle,
  jobs: ListTodo,
  users: Users,
  roles: ShieldCheck,
  dashboard: LayoutDashboard,
  sparks: Zap,
  embers: Flame,
  servers: Server,
  schedules: CalendarClock,
};

export function NavigationIcon({
  name,
  filled = false,
}: {
  name: NavigationIconName;
  filled?: boolean;
}) {
  const Icon = icons[name];
  return <Icon fill={filled ? "currentColor" : "none"} aria-hidden="true" />;
}
