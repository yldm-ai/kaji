import type { ReactNode } from "react";
import { SHOTS } from "../../data/shots";
import { useSite } from "../layout/SiteContext";
import { Command } from "../ui/Command";
import { Points } from "../ui/Points";
import { Shot, type ShotSource } from "../ui/Shot";

interface StepProps {
  title: string;
  text: string;
  points: readonly string[];
  /** The same step from a terminal. */
  command: string;
  children: ReactNode;
}

function Step({ title, text, points, command, children }: StepProps) {
  return (
    <li className="grid gap-x-10 gap-y-8 border-t border-ink pt-6 [counter-increment:step] lg:grid-cols-12">
      <div className="min-w-0 lg:col-span-5">
        <h3 className="flex gap-4 text-3xl leading-[1.12] font-semibold before:text-blue before:content-[counter(step)] sm:text-4xl">
          <span>{title}</span>
        </h3>
        <p className="mt-5 text-lg leading-relaxed text-ink-soft">{text}</p>
        <Points items={points} />
        <Command command={command} className="mt-6" />
      </div>
      <div className="min-w-0 lg:col-span-7">{children}</div>
    </li>
  );
}

function Picture({ source, alt, narrow = false }: { source: ShotSource; alt: string; narrow?: boolean }) {
  return (
    <div className="grid h-full place-items-center rounded-xl bg-tray p-3 sm:p-8">
      <Shot
        source={source}
        alt={alt}
        sizes={narrow ? "(min-width: 640px) 416px, 88vw" : "(min-width: 1024px) 620px, 88vw"}
        className={`rounded-lg shadow-window ${narrow ? "mx-auto max-w-[26rem]" : ""}`}
      />
    </div>
  );
}

/** One task from beginning to end. The images show the same task, in the order it happens. */
export function TaskBand() {
  const { t } = useSite();
  const { task, ask, crew, control, review } = t.home;
  return (
    <section className="wrap pb-20 sm:pb-28">
      <h2 className="max-w-[16em] text-4xl leading-[1.06] font-semibold sm:text-6xl">{task.title}</h2>
      <ol className="mt-12 grid gap-16 [counter-reset:step] sm:mt-16 sm:gap-24">
        <Step {...ask} command={'kaji run --provider claude "Limit API requests"'}>
          <Picture source={SHOTS.ask} alt={ask.imageAlt} />
        </Step>
        <Step {...crew} command={'kaji run --provider codex "Review the limiter"'}>
          <Picture source={SHOTS.crew} alt={crew.imageAlt} narrow />
        </Step>
        <Step {...control} command="kaji permit ls">
          <Picture source={SHOTS.control} alt={control.imageAlt} />
        </Step>
        <Step {...review} command="kaji forge checks 128">
          <Picture source={SHOTS.review} alt={review.imageAlt} />
        </Step>
      </ol>
    </section>
  );
}
