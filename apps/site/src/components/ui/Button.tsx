export type ButtonTone = "primary" | "white" | "quiet";

const TONES: Record<ButtonTone, string> = {
  primary: "bg-blue text-white hover:bg-blue-deep",
  white: "bg-white text-ink hover:bg-tray",
  quiet: "text-ink ring-1 ring-inset ring-ink/20 hover:bg-mist",
};

/** Classes rather than a component, since the same button is used on links, page links and buttons. */
export function button(tone: ButtonTone, size: "md" | "lg" = "lg"): string {
  const box = size === "lg" ? "min-h-12 px-5 text-[1.0625rem]" : "min-h-10 px-4 text-[0.9375rem]";
  return `inline-flex cursor-pointer items-center justify-center gap-2.5 rounded-lg font-semibold transition-colors ${box} ${TONES[tone]}`;
}
