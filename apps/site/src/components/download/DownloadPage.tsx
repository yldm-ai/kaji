import {
  CLI_FILES,
  findFile,
  INSTALL_COMMANDS,
  installerVersion,
  LATEST_RELEASE_URL,
  PACKAGES,
  RELEASES_URL,
  STUDIO_RELEASE_URL,
  useLatestRelease,
  type Platform,
  type Product,
  type Release,
  type ReleaseFile,
} from "../../data/releases";
import { PlatformMark } from "../brand/PlatformMarks";
import { PageHeader } from "../layout/PageHeader";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { Command } from "../ui/Command";
import { usePlatform } from "./usePlatform";

const PLATFORMS: Platform[] = ["macos", "linux"];

const megabyteFormatters = new Map<string, Intl.NumberFormat>();
const dateFormatters = new Map<string, Intl.DateTimeFormat>();

function megabytes(bytes: number, language: string): string {
  let formatter = megabyteFormatters.get(language);
  if (!formatter) {
    formatter = new Intl.NumberFormat(language, { style: "unit", unit: "megabyte", maximumFractionDigits: 0 });
    megabyteFormatters.set(language, formatter);
  }
  return formatter.format(bytes / 1_000_000);
}

/** The size of a file, after its version when that is not the version of the release. */
function fileDetails(file: ReleaseFile, release: Release | undefined, language: string, product: Product): string {
  const version = installerVersion(file, product);
  const size = megabytes(file.size, language);
  return version && version !== release?.tag_name.replace(/^v/, "") ? `${version} · ${size}` : size;
}

function formatReleaseDate(iso: string, language: string): string {
  let formatter = dateFormatters.get(language);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(language, { dateStyle: "long" });
    dateFormatters.set(language, formatter);
  }
  return formatter.format(new Date(iso));
}

/** The files of a product for one platform, or that there are none yet. */
function Files({ product, platform }: { product: Product; platform: Platform }) {
  const { t, locale } = useSite();
  const { data: release } = useLatestRelease(true, product);
  const page = product === "studio" ? STUDIO_RELEASE_URL : LATEST_RELEASE_URL;
  // Before the release is known, and when it cannot be read, each button leads to its page. A release may lack a file.
  const packages = PACKAGES[platform].filter(({ format }) => !release || findFile(release, platform, format, product));
  if (packages.length === 0) return <p className="text-ink-soft">{t.download.notYet}</p>;
  // Nobody knows yet for which systems Kaji Studio has files, so no button names one.
  if (!release && product === "studio") {
    return (
      <a href={page} className={`${pill("ghost-day")} w-full`}>
        {t.download.allFiles}
      </a>
    );
  }
  return (
    <div className={`grid gap-2.5 ${packages.length > 1 ? "sm:grid-cols-2" : ""}`}>
      {packages.map(({ format }) => {
        const file = findFile(release, platform, format, product);
        return (
          <a
            key={format}
            href={file?.browser_download_url ?? page}
            className={`${pill(product === "kaji" && platform === "macos" ? "royal" : "ghost-day")} w-full`}
          >
            {t.download.formats[format]}
            <span className="text-[0.9375rem] font-normal tabular-nums opacity-80">
              {file ? fileDetails(file, release, locale.code, product) : ""}
            </span>
          </a>
        );
      })}
    </div>
  );
}

export function DownloadPage() {
  const { t, locale } = useSite();
  const current = usePlatform();
  const { data: release, isError } = useLatestRelease();

  return (
    <>
      <PageHeader title={t.download.title}>
        <p className="min-h-14 text-lg text-moon" aria-live="polite">
          {release ? (
            <>
              <a href={RELEASES_URL} className="font-semibold text-white underline-offset-4 hover:underline">
                {t.download.latest.replace("{version}", release.tag_name.replace(/^v/, ""))}
              </a>
              {release.published_at ? (
                <span className="block">
                  {t.download.released.replace("{date}", formatReleaseDate(release.published_at, locale.code))}
                </span>
              ) : null}
            </>
          ) : isError ? (
            t.download.unavailable
          ) : null}
        </p>
      </PageHeader>

      <section className="bg-linear-to-b from-pale to-white pb-20">
        <ul className="wrap relative -mt-14 grid gap-5 lg:grid-cols-2">
          {PLATFORMS.map((platform) => {
            const text = t.download[platform];
            const mine = platform === current;
            return (
              <li
                key={platform}
                className={`flex flex-col rounded-2xl bg-white p-7 shadow-day ${mine ? "outline-3 outline-azure" : ""}`}
              >
                <div className="flex items-center gap-3">
                  <PlatformMark id={platform} className="size-7" />
                  <h2 className="text-2xl font-semibold">{text.name}</h2>
                  {mine ? (
                    <span className="ml-auto rounded-full bg-ice px-3 py-1 text-sm font-semibold text-royal">
                      {t.download.forYou}
                    </span>
                  ) : null}
                </div>
                <p className="mt-2 mb-7 text-ink-soft">{text.requires}</p>
                <div className="mt-auto">
                  <Files product="kaji" platform={platform} />
                </div>
              </li>
            );
          })}
        </ul>
        <p className="wrap mt-8 text-ink-soft">{t.download.updates}</p>
      </section>

      <section className="bg-white pb-20">
        <div className="wrap">
          <h2 className="text-2xl font-semibold sm:text-3xl">{t.download.studio}</h2>
          <p className="mt-4 max-w-prose leading-relaxed text-ink-soft">{t.download.studioText}</p>
          <ul className="mt-8 grid gap-x-16 gap-y-10 lg:grid-cols-2">
            {PLATFORMS.map((platform) => (
              <li key={platform} className="flex flex-col">
                <h3 className="mb-4 flex items-center gap-2.5 font-sans font-semibold">
                  <PlatformMark id={platform} className="size-5" />
                  {t.download[platform].name}
                </h3>
                <Files product="studio" platform={platform} />
              </li>
            ))}
          </ul>
        </div>
      </section>

      <section className="bg-white pb-24">
        <div className="wrap grid gap-x-16 gap-y-14 lg:grid-cols-2">
          <div className="min-w-0">
            <h2 className="text-2xl font-semibold sm:text-3xl">{t.download.terminal}</h2>
            <h3 className="mt-6 mb-2 font-sans font-semibold">
              {t.download.macos.name}, {t.download.linux.name}
            </h3>
            <Command command={INSTALL_COMMANDS.app} />
            <h3 className="mt-5 mb-2 font-sans font-semibold">{t.download.terminalLinux}</h3>
            <Command command={INSTALL_COMMANDS.service} />
          </div>
          <div>
            <h2 className="text-2xl font-semibold sm:text-3xl">{t.download.cli}</h2>
            <p className="mt-4 leading-relaxed text-ink-soft">{t.download.cliText}</p>
            <ul className="mt-5 flex flex-wrap gap-2.5">
              {CLI_FILES.map((file) => (
                <li key={file.url}>
                  <a href={file.url} className={pill("ghost-day", "md")}>
                    <PlatformMark id={file.platform} className="size-4" />
                    {file.name}
                  </a>
                </li>
              ))}
            </ul>
            <h2 className="mt-12 text-2xl font-semibold sm:text-3xl">{t.download.phone}</h2>
            <p className="mt-4 leading-relaxed text-ink-soft">{t.download.phoneText}</p>
          </div>
        </div>
      </section>
    </>
  );
}
