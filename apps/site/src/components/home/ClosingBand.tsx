import { DownloadButton } from "../download/DownloadButton";
import { useSite } from "../layout/SiteContext";

export function ClosingBand() {
  const { t } = useSite();
  return (
    <section className="bg-blue text-white">
      <div className="wrap grid gap-x-10 gap-y-7 py-20 sm:py-28 lg:grid-cols-12 lg:items-end">
        <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl lg:col-span-7">{t.home.closing.title}</h2>
        <div className="lg:col-span-5">
          <p className="text-lg leading-relaxed">{t.home.closing.text}</p>
          <div className="mt-7">
            <DownloadButton tone="white" />
          </div>
        </div>
      </div>
    </section>
  );
}
