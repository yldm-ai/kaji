import { BUILT_IN_AGENTS, PLUGIN_AGENTS, PRESET_AGENTS } from "../../data/agents";
import { HomeBrandMark } from "../brand/HomeBrandMarks";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { ArrowIcon } from "../ui/icons";

const FEATURED = ["antigravity", "goose", "amp-acp", "grok", "qwen-code", "cline"];
const OPTIONAL_BY_ID = new Map([...PLUGIN_AGENTS, ...PRESET_AGENTS].map((agent) => [agent.id, agent]));
const HOME_AGENTS = [
  // The band is about agents that people have already.
  ...BUILT_IN_AGENTS.filter((agent) => agent.id !== "kaji"),
  ...FEATURED.flatMap((id) => {
    const agent = OPTIONAL_BY_ID.get(id);
    return agent ? [agent] : [];
  }),
];

export function AgentsBand() {
  const { t } = useSite();
  return (
    <section className="wrap py-20 sm:py-28">
      <div className="grid gap-x-10 gap-y-4 lg:grid-cols-12 lg:items-end">
        <h2 className="text-3xl leading-tight font-semibold sm:text-[2.5rem] lg:col-span-7">{t.home.agents.title}</h2>
        <div className="lg:col-span-5">
          <p className="text-lg leading-relaxed text-ink-soft">{t.home.agents.text}</p>
          <PageLink
            page="/agents"
            className="mt-2 inline-flex min-h-11 items-center gap-2 font-semibold text-blue underline-offset-4 hover:underline"
          >
            {t.home.agents.more}
            <ArrowIcon className="size-[1.125rem]" />
          </PageLink>
        </div>
      </div>
      {/* Every cell draws its right and bottom line, and the list the other two. */}
      <ul className="mt-10 grid grid-cols-2 border-t border-l border-line lg:grid-cols-7">
        {HOME_AGENTS.map((agent) => (
          <li
            key={agent.id}
            className="flex min-h-14 items-center gap-2.5 border-r border-b border-line px-4 font-medium lg:min-h-28 lg:flex-col lg:items-start lg:justify-between lg:p-4"
          >
            <HomeBrandMark id={agent.mark ?? agent.id} className="size-5 lg:size-6" />
            {agent.name}
          </li>
        ))}
      </ul>
    </section>
  );
}
