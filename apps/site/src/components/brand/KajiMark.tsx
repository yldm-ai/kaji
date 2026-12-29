import { useId } from "react";

interface KajiMarkProps {
  className?: string;
  /** The ground the mark stands on. */
  on?: "light" | "dark";
}

/** Colors of the apps' own marks, `kaji-mark-light.svg` and `kaji-mark-dark.svg` in `apps/internal/ui/theme/brand`. */
const COLORS = {
  light: {
    stem: ["#2373FC", "#084CDE"],
    tail: ["#041F91", "#0043FF", "#1062F9"],
    wing: ["#59DBFA", "#00ADFF", "#00E9E1"],
  },
  dark: {
    stem: ["#FFFFFF", "#DCEAFF"],
    tail: ["#1635AD", "#1856FC", "#3489FF"],
    wing: ["#4EC8FF", "#00CAFF", "#35FFEE"],
  },
};

export function KajiMark({ className = "h-7 w-7", on = "light" }: KajiMarkProps) {
  const id = useId();
  const { stem, tail, wing } = COLORS[on];
  return (
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="232 205 618 581" className={className} aria-hidden="true">
      <defs>
        <linearGradient id={`${id}-stem`} x2="1" y2=".35">
          <stop stopColor={stem[0]} />
          <stop offset="1" stopColor={stem[1]} />
        </linearGradient>
        <linearGradient id={`${id}-tail`} x1=".18" y1=".06" x2=".63" y2=".8">
          <stop stopColor={tail[0]} />
          <stop offset=".45" stopColor={tail[1]} />
          <stop offset="1" stopColor={tail[2]} />
        </linearGradient>
        <linearGradient id={`${id}-wing`} x1="0" y1=".8" x2=".87" y2=".07">
          <stop stopColor={wing[0]} />
          <stop offset=".24" stopColor={wing[1]} />
          <stop offset="1" stopColor={wing[2]} />
        </linearGradient>
      </defs>
      <path
        fill={`url(#${id}-stem)`}
        d="M236 743L296 331Q305 266 359 266H423Q456 266 450 299L378 750Q373 782 350 782H267Q231 782 236 743Z"
      />
      <path
        fill={`url(#${id}-tail)`}
        d="M359 597Q367 550 448 551Q531 601 709 782L496 741Q482 739 471 730L373 645Q356 628 359 597Z"
      />
      <path
        fill={`url(#${id}-wing)`}
        d="M359 618C347 591 393 468 419 419C484 360 698 269 846 209C677 408 628 493 535 525C455 554 355 561 359 618Z"
      />
    </svg>
  );
}
