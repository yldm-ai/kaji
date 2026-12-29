import { findFile, useLatestRelease } from "../../data/releases";
import { PlatformMark } from "../brand/PlatformMarks";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { button, type ButtonTone } from "../ui/Button";
import { usePlatform } from "./usePlatform";

/** Downloads the right file when it is known, and otherwise leads to the download page. */
export function DownloadButton({ tone = "primary" }: { tone?: ButtonTone }) {
  const { t } = useSite();
  const platform = usePlatform();
  // Linux has a file for each kind of system, and the page lists them.
  const canDownloadDirectly = Boolean(platform && platform !== "linux");
  const { data } = useLatestRelease(canDownloadDirectly);
  const file = canDownloadDirectly && platform ? findFile(data, platform) : undefined;
  if (!platform || !file) {
    return (
      <PageLink page="/download" className={button(tone)}>
        {t.home.hero.downloadAny}
      </PageLink>
    );
  }
  return (
    <a href={file.browser_download_url} className={button(tone)}>
      <PlatformMark id={platform} className="size-5" />
      {t.home.hero.download.replace("{platform}", t.download[platform].name)}
    </a>
  );
}
