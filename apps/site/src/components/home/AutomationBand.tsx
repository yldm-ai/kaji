import { SHOTS } from "../../data/shots";
import { useSite } from "../layout/SiteContext";
import { Shot } from "../ui/Shot";

export function AutomationBand() {
  const { t } = useSite();
  const { title, text, points, imageAlt } = t.home.automation;
  return (
    <section className="bg-night py-20 text-white sm:py-28">
      <div className="wrap">
        <div className="grid gap-x-10 gap-y-5 lg:grid-cols-12 lg:items-end">
          <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl lg:col-span-7">{title}</h2>
          <p className="text-lg leading-relaxed text-moon lg:col-span-5">{text}</p>
        </div>
        <Shot
          source={SHOTS.board}
          alt={imageAlt}
          sizes="(min-width: 1248px) 1184px, 94vw"
          className="mt-12 rounded-xl ring-1 ring-white/12"
        />
        <ul className="mt-10 grid gap-x-10 sm:grid-cols-2 lg:grid-cols-4">
          {points.map((point) => (
            <li key={point} className="border-t border-white/20 py-4 leading-relaxed text-moon">
              {point}
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
