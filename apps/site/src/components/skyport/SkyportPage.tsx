import { SHOTS } from "../../data/shots";
import { DownloadButton } from "../download/DownloadButton";
import { useSite } from "../layout/SiteContext";
import { Shot, type ShotSource } from "../ui/Shot";

function Place({
  title,
  text,
  shot,
  className = "",
}: {
  title: string;
  text: string;
  shot: ShotSource;
  className?: string;
}) {
  return (
    <figure className={className}>
      <Shot source={shot} alt="" sizes="(min-width: 1024px) 760px, 94vw" className="rounded-xl" />
      <figcaption className="mt-4">
        <h3 className="text-xl font-semibold">{title}</h3>
        <p className="mt-1 text-moon">{text}</p>
      </figcaption>
    </figure>
  );
}

export function SkyportPage() {
  const { t } = useSite();
  const { places, steps } = t.skyport;
  return (
    <>
      <section className="bg-night text-white">
        <div className="wrap grid gap-x-10 gap-y-5 py-12 sm:py-20 lg:grid-cols-12 lg:items-end">
          <h1 className="page-title font-semibold lg:col-span-7">{t.skyport.title}</h1>
          <p className="text-lg leading-relaxed text-moon lg:col-span-5">{t.skyport.lead}</p>
        </div>
        <Shot source={SHOTS.gate} alt={t.skyport.gateAlt} sizes="100vw" eager className="mx-auto max-w-[96rem]" />
      </section>

      <section className="py-20 sm:py-28">
        <div className="wrap">
          <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl">{steps.title}</h2>
          <ol className="mt-12 grid gap-x-12 gap-y-10 md:grid-cols-3">
            {steps.items.map((step, index) => (
              <li key={step.title} className="border-t border-ink pt-5">
                <span className="text-3xl font-semibold text-blue" aria-hidden="true">
                  {index + 1}
                </span>
                <h3 className="mt-3 text-2xl font-semibold">{step.title}</h3>
                <p className="mt-3 leading-relaxed text-ink-soft">{step.text}</p>
              </li>
            ))}
          </ol>
          <p className="mt-12 max-w-[46rem] leading-relaxed text-ink-soft">{t.skyport.demo}</p>
        </div>
      </section>

      <section className="bg-night py-20 text-white sm:py-28">
        <div className="wrap">
          <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl">{places.title}</h2>
          <div className="mt-12 grid gap-10 lg:grid-cols-2">
            <Place
              title={places.waterfront}
              text={places.waterfrontText}
              shot={SHOTS.waterfront}
              className="lg:col-span-2"
            />
            <Place title={places.guild} text={places.guildText} shot={SHOTS.guild} />
            <Place title={places.atlas} text={places.atlasText} shot={SHOTS.atlas} />
          </div>
          <div className="mt-16 border-t border-white/20 pt-8">
            <DownloadButton tone="white" />
            <p className="mt-6 max-w-[38rem] text-moon">{t.skyport.skip}</p>
            <a
              href="/models/"
              className="mt-3 inline-flex min-h-11 items-center font-semibold underline underline-offset-4"
            >
              {t.skyport.models}
            </a>
          </div>
        </div>
      </section>
    </>
  );
}
