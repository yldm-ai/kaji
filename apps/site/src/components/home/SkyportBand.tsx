import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { Compass } from "../ui/Compass";
import { ArrowIcon } from "../ui/icons";

export function SkyportBand() {
  const { t } = useSite();
  return (
    <section className="relative overflow-hidden bg-linear-to-b from-night-700 to-night-950 py-24 text-white sm:py-32">
      <div className="stars absolute inset-0 opacity-60" />
      <Compass className="compass-turn absolute -top-40 -right-64 w-[44rem] max-w-none text-star/15" />
      <div className="wrap relative">
        <div className="max-w-[40rem]">
          <h2 className="text-4xl leading-[1.05] font-semibold sm:text-6xl">{t.home.skyport.title}</h2>
          <p className="mt-5 text-lg leading-relaxed text-moon sm:text-xl">{t.home.skyport.text}</p>
          <PageLink page="/skyport" className={`${pill("white")} mt-8`}>
            {t.home.skyport.more}
            <ArrowIcon className="size-[1.125rem]" />
          </PageLink>
        </div>
      </div>
    </section>
  );
}
