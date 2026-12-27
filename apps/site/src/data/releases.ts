import { useEffect, useSyncExternalStore } from "react";

export const GITHUB_REPO = "yldm-ai/kaji";
export const GITHUB_URL = `https://github.com/${GITHUB_REPO}`;
export const RELEASES_URL = `${GITHUB_URL}/releases`;
export const LATEST_RELEASE_URL = `${RELEASES_URL}/latest`;
const LATEST_FILES = `${LATEST_RELEASE_URL}/download`;
/** Kaji Studio has a release of its own that keeps its address and gathers its files. */
export const STUDIO_RELEASE_URL = `${RELEASES_URL}/tag/studio-feed`;

export type Platform = "macos" | "linux";
export type Product = "kaji" | "studio";
export type PackageFormat = "dmg" | "debX64" | "debArm64" | "appImageX64" | "appImageArm64";

export const INSTALL_COMMANDS = {
  // The desktop app, on macOS and on Linux.
  app: `curl -fsSL ${LATEST_FILES}/install.sh | sh`,
  // The background service alone, for a computer without a desktop.
  service: `curl -fL --create-dirs -o ~/.local/bin/kaji-cli ${LATEST_FILES}/kaji-cli-linux-$(uname -m | sed "s/x86_64/amd64/;s/aarch64/arm64/") && chmod +x ~/.local/bin/kaji-cli && ~/.local/bin/kaji-cli daemon service install`,
} as const;

/** The command line tool has the same file name in every release, so GitHub's "latest" address works without the API. */
export const CLI_FILES: { platform: Platform; name: string; url: string }[] = [
  { platform: "macos", name: "macOS (Apple silicon)", url: `${LATEST_FILES}/kaji-cli-darwin-arm64` },
  { platform: "macos", name: "macOS (Intel)", url: `${LATEST_FILES}/kaji-cli-darwin-amd64` },
  { platform: "linux", name: "Linux (x86-64)", url: `${LATEST_FILES}/kaji-cli-linux-amd64` },
  { platform: "linux", name: "Linux (ARM64)", url: `${LATEST_FILES}/kaji-cli-linux-arm64` },
];

export const PACKAGES: Record<Platform, { format: PackageFormat; ending: string }[]> = {
  macos: [{ format: "dmg", ending: "-macos-arm64.dmg" }],
  linux: [
    { format: "debX64", ending: "-linux-x64.deb" },
    { format: "debArm64", ending: "-linux-arm64.deb" },
    { format: "appImageX64", ending: "-linux-x64.AppImage" },
    { format: "appImageArm64", ending: "-linux-arm64.AppImage" },
  ],
};

const INSTALLER_NAMES: Record<Product, RegExp> = {
  kaji: /^kaji-(\d+(?:\.\d+)+)-/,
  studio: /^kaji-studio-(\d+(?:\.\d+)+)-/,
};

export interface ReleaseFile {
  name: string;
  browser_download_url: string;
  size: number;
}

export interface Release {
  tag_name: string;
  published_at: string | null;
  assets: ReleaseFile[];
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parseReleaseFile(value: unknown): ReleaseFile {
  if (!isRecord(value)) throw new TypeError("Invalid release asset");
  const { name, browser_download_url, size } = value;
  if (typeof name !== "string") throw new TypeError("Invalid asset name");
  if (typeof browser_download_url !== "string") throw new TypeError("Invalid asset URL");
  // Validates well-formed absolute URL, matching z.url().
  new URL(browser_download_url);
  if (typeof size !== "number" || !Number.isFinite(size)) throw new TypeError("Invalid asset size");
  return { name, browser_download_url, size };
}

export const ReleaseSchema = {
  parse(value: unknown): Release {
    if (!isRecord(value)) throw new TypeError("Invalid release payload");
    const { tag_name, published_at, assets } = value;
    if (typeof tag_name !== "string") throw new TypeError("Invalid release tag_name");
    if (published_at !== null && typeof published_at !== "string") {
      throw new TypeError("Invalid release published_at");
    }
    if (!Array.isArray(assets)) throw new TypeError("Invalid release assets");
    return {
      tag_name,
      published_at,
      assets: assets.map(parseReleaseFile),
    };
  },
};

/** The newest file of a product in a release, which may hold those of several versions. */
export function findFile(
  release: Release | undefined,
  platform: Platform,
  format?: PackageFormat,
  product: Product = "kaji",
): ReleaseFile | undefined {
  const wanted = PACKAGES[platform].find((item) => !format || item.format === format);
  if (!wanted) return undefined;
  return release?.assets
    .filter((asset) => asset.name.endsWith(wanted.ending) && installerVersion(asset, product))
    .sort((a, b) =>
      installerVersion(b, product)!.localeCompare(installerVersion(a, product)!, "en", { numeric: true }),
    )[0];
}

/** The version in the name of an installer. A release that builds only the commands carries the installers of an earlier one. */
export function installerVersion(file: ReleaseFile, product: Product = "kaji"): string | undefined {
  return INSTALLER_NAMES[product].exec(file.name)?.[1];
}

/** The desktop platform of a browser, or undefined on systems Kaji has no release for, such as phones, tablets and Windows. */
export function detectPlatform(userAgent: string, touchPoints = 0): Platform | undefined {
  if (/iphone|ipad|ipod|android/i.test(userAgent)) return undefined;
  // iPadOS reports itself as a Mac, but no Mac has a touch screen.
  if (/macintosh/i.test(userAgent)) return touchPoints > 1 ? undefined : "macos";
  if (/linux|x11/i.test(userAgent)) return "linux";
  return undefined;
}

const RELEASE_STALE_MS = 5 * 60_000;

interface ReleaseState {
  readonly data: Release | undefined;
  readonly isError: boolean;
}

const EMPTY_RELEASE_STATE: ReleaseState = { data: undefined, isError: false };

class ReleaseStore {
  private state = EMPTY_RELEASE_STATE;
  private fetchedAt = 0;
  private inFlight: Promise<void> | undefined;
  private readonly listeners = new Set<() => void>();

  constructor(private readonly path: string) {}

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.state;

  private async fetchOnce(): Promise<Release> {
    const response = await fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/${this.path}`, {
      headers: { Accept: "application/vnd.github+json" },
    });
    if (!response.ok) throw new Error(`GitHub answered ${response.status}`);
    return ReleaseSchema.parse(await response.json());
  }

  ensure() {
    if (this.inFlight) return;
    if (this.state.data && Date.now() - this.fetchedAt < RELEASE_STALE_MS) return;

    this.inFlight = (async () => {
      try {
        let data: Release;
        try {
          data = await this.fetchOnce();
        } catch {
          data = await this.fetchOnce();
        }
        this.fetchedAt = Date.now();
        this.state = { data, isError: false };
      } catch {
        this.state = { data: this.state.data, isError: true };
      } finally {
        this.inFlight = undefined;
        for (const listener of this.listeners) listener();
      }
    })();
  }
}

const STORES: Record<Product, ReleaseStore> = {
  kaji: new ReleaseStore("latest"),
  studio: new ReleaseStore("tags/studio-feed"),
};

const serverSnapshot = () => EMPTY_RELEASE_STATE;

export function useLatestRelease(enabled = true, product: Product = "kaji"): ReleaseState {
  const store = STORES[product];
  const state = useSyncExternalStore(store.subscribe, store.snapshot, serverSnapshot);
  useEffect(() => {
    if (enabled) store.ensure();
  }, [enabled, store]);
  return state;
}
