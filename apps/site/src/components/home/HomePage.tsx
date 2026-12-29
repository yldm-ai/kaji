import { AgentsBand } from "./AgentsBand";
import { AutomationBand } from "./AutomationBand";
import { ClosingBand } from "./ClosingBand";
import { Hero } from "./Hero";
import { HostsBand } from "./HostsBand";
import { SkyportBand } from "./SkyportBand";
import { TaskBand } from "./TaskBand";

export function HomePage() {
  return (
    <>
      <Hero />
      <AgentsBand />
      <TaskBand />
      <AutomationBand />
      <HostsBand />
      <SkyportBand />
      <ClosingBand />
    </>
  );
}
