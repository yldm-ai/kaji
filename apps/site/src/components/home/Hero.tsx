import { SHOTS } from "../../data/shots";
import { DownloadButton } from "../download/DownloadButton";
import { useSite } from "../layout/SiteContext";
import { Shot } from "../ui/Shot";

export function Hero() {
  const { t } = useSite();
  return (
    <section className="wrap pt-12 sm:pt-20">
      <div className="grid gap-x-10 gap-y-7 lg:grid-cols-12 lg:items-end">
        <h1 className="page-title font-semibold lg:col-span-7">{t.home.hero.title}</h1>
        <div className="lg:col-span-5">
          <p className="text-lg leading-relaxed text-ink-soft">{t.home.hero.lead}</p>
          <div className="mt-7 flex flex-wrap items-center gap-x-4 gap-y-3">
            <DownloadButton />
            <p className="text-[0.9375rem] text-ink-soft">{t.home.hero.platforms}</p>
          </div>
        </div>
      </div>
      <div className="mt-10 overflow-hidden rounded-xl bg-sky px-3 pt-3 sm:mt-14 sm:px-10 sm:pt-10">
        <Shot
          source={SHOTS.hero}
          alt={t.home.hero.imageAlt}
          sizes="(min-width: 1248px) 1104px, 88vw"
          eager
          className="rounded-t-lg shadow-window"
        />
      </div>
    </section>
  );
}
