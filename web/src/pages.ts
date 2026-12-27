import type { IconName } from "./Icons";

export type NavPage =
  | "home" | "map" | "racks" | "floors" | "domains" | "ipam" | "exposure" | "models"
  | "services" | "health" | "backups" | "power" | "updates" | "configs" | "alerts" | "logs" | "media"
  | "notes" | "recovery" | "assets" | "labels" | "showcase"
  | "start" | "sources" | "account";

export type PageGroup = "Overview" | "Network" | "Monitoring" | "Docs" | "Setup";

export interface PageInfo {
  page: NavPage;
  label: string;
  icon: IconName;
  group: PageGroup;
  about: string;
  start: boolean;
}

const page = (p: NavPage, label: string, icon: IconName, group: PageGroup, about: string, start = true): PageInfo => ({
  page: p, label, icon, group, about, start,
});

export const pages: PageInfo[] = [
  page("map", "Map", "map", "Network", "The live topology: devices, cables, what's up."),
  page("racks", "Racks", "rack", "Network", "Your racks, what's mounted where, and the patching."),
];

export const groups: PageGroup[] = ["Network"];

export function pageInfo(p: string): PageInfo | undefined {
  return pages.find((x) => x.page === p);
}

export const defaultNav: NavPage[] = ["map", "racks"];

export const fixedPage: NavPage = "account";
