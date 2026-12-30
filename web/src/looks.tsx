import { useId, type ReactNode } from "react";
import type { Role } from "./api";

/** What a teammate's face shows. */
export type Mood = "idle" | "working" | "asking" | "failed";

const hues: Record<string, string> = {
  amber: "#ffb52e", blue: "#4b9dff", green: "#4fd07f", pink: "#ff86bd", coral: "#ff7a5c", violet: "#a684ff", teal: "#2fc9bd",
};
const dark = "#15120f", cream = "#fff4dc", beak = "#ffb020";

type Paint = { body: string; deep: string; light: string };
type Animal = {
  /** Drawn behind the eyes and in front of them. */
  back: (p: Paint) => ReactNode; front?: (p: Paint) => ReactNode;
  /** Where the eyes sit: the middle between them, half the gap, and their size. */
  eyes: [y: number, gap: number, size: number];
};

const Spots = ({ at, fill, r }: { at: [number, number][]; fill: string; r: number }) => <>{at.map(([x, y]) => <circle key={`${x} ${y}`} cx={x} cy={y} r={r} fill={fill} />)}</>;
const around = (n: number, from: number, to: number, r: number, cx: number, cy: number) =>
  Array.from({ length: n }, (_, i) => { const a = ((from + ((to - from) * i) / (n - 1)) * Math.PI) / 180; return [+(cx + r * Math.cos(a)).toFixed(1), +(cy + r * Math.sin(a)).toFixed(1)] as [number, number]; });

// Every one of these hatches from an egg. The outline alone should tell them
// apart, because in the sidebar they are small.
const animals: Record<string, Animal> = {
  chick: {
    back: (p) => <><path d="M31 12C26 7 27 2 32 1c-1 3 1 5 3 5 2-1 4-1 5 1-2 0-4 2-5 5Z" fill={p.deep} /><circle cx="32" cy="35" r="25" fill={p.body} /></>,
    front: () => <path d="M26.500 40.500Q32 35.500 37.500 40.500 35 46.500 32 46.500T26.500 40.500Z" fill="#ff7b2e" />,
    eyes: [33, 11, 3.6],
  },
  owl: {
    back: (p) => (
      <>
        <path d="M7 7c7-1 13 2 17 6h16c4-4 10-7 17-6-1 6 0 11 1 17 4 23-7 36-26 36S2 47 6 24C7 18 8 13 7 7Z" fill={p.body} />
        <path d="M7 7c7-1 13 2 17 6l-9 7C10 18 7 13 7 7ZM57 7c-7-1-13 2-17 6l9 7c5-2 8-7 8-13Z" fill={p.deep} />
        <circle cx="20.500" cy="31" r="12.500" fill={cream} /><circle cx="43.500" cy="31" r="12.500" fill={cream} />
        <path d="M22 52q3 3 6 0M29 56q3 3 6 0M36 52q3 3 6 0" stroke={p.deep} strokeWidth="2.200" strokeLinecap="round" fill="none" />
      </>
    ),
    front: () => <path d="M32 34c3 2 4.500 5 4 7.500L32 47l-4-5.500c-.5-2.500 1-5.500 4-7.500Z" fill="#ff7b2e" />,
    eyes: [31, 11.5, 5.2],
  },
  penguin: {
    back: (p) => (
      <>
        <path d="M32 3c16 0 25 13 25 31 0 16-9 26-25 26S7 50 7 34C7 16 16 3 32 3Z" fill={p.body} />
        <path d="M32 24c-4-8-19-7-19 9 0 14 8 22 19 22s19-8 19-22c0-16-15-17-19-9Z" fill="#f7fbff" />
        <circle cx="18.500" cy="42" r="3.200" fill="#ff9db0" opacity=".7" /><circle cx="45.500" cy="42" r="3.200" fill="#ff9db0" opacity=".7" />
      </>
    ),
    front: () => <path d="M24.500 41.500Q32 35 39.500 41.500 36 47 32 47t-7.500-5.500Z" fill={beak} />,
    eyes: [33.5, 9, 3.7],
  },
  dino: {
    back: (p) => (
      <>
        <path d="M13 20 15.500 7q1-3 3.500-1l7 8L30 3q2-3.500 4 0l4 11 7-8q2.500-2 3.500 1L51 20Z" fill={p.deep} strokeLinejoin="round" />
        <path d="M22 12h20c10 0 16 7 16 17v13c0 11-9 18-26 18S6 53 6 42V29c0-10 6-17 16-17Z" fill={p.body} />
        <ellipse cx="32" cy="46.500" rx="20.500" ry="11" fill={p.light} />
      </>
    ),
    front: (p) => <><circle cx="27" cy="41.500" r="1.500" fill={p.deep} /><circle cx="37" cy="41.500" r="1.500" fill={p.deep} /><path d="M20 48q12 6 24 0" stroke={dark} strokeWidth="2.200" strokeLinecap="round" fill="none" /><path d="m37 50.300 4.500-1.300-1 4.500Z" fill="#fff" /></>,
    eyes: [28.5, 12.5, 4.2],
  },
  peacock: {
    back: (p) => (
      <>
        <Spots at={around(7, -200, 20, 21.5, 32, 32)} r={9.5} fill={p.deep} />
        <Spots at={around(7, -200, 20, 23, 32, 32)} r={5} fill="#ffd84d" />
        <Spots at={around(7, -200, 20, 23, 32, 32)} r={2.6} fill="#5b6cff" />
        <path d="M32 17c12 0 19 9 19 21 0 13-7 22-19 22s-19-9-19-22c0-12 7-21 19-21Z" fill={p.body} />
      </>
    ),
    front: () => <><path d="M27 42q5-4.500 10 0-2 6.500-5 6.500T27 42Z" fill={beak} /><circle cx="19" cy="43" r="3" fill="#ff5fa2" opacity=".6" /><circle cx="45" cy="43" r="3" fill="#ff5fa2" opacity=".6" /></>,
    eyes: [35.5, 9, 3.6],
  },
  rooster: {
    back: (p) => (
      <>
        <path d="M17 19C12 11 18 4 24 9 25 0 37-1 38 8c7-4 13 3 8 11Z" fill="#d92f3f" />
        <circle cx="32" cy="36" r="24" fill={p.body} />
        <path d="M27 47c-4 5-2 11 2 11 2 0 3-2 3-4 0 2 1 4 3 4 4 0 6-6 2-11Z" fill="#d92f3f" />
      </>
    ),
    front: () => <><path d="M21.500 40.500 32 34l10.500 6.500L32 44Z" fill={beak} /><path d="M24.500 43 32 45.500 39.500 43 32 50.500Z" fill="#e88a00" /></>,
    eyes: [30, 11.5, 3.8],
  },
  octopus: {
    back: (p) => (
      <>
        <path d="M32 4c16 0 25 11 25 25 0 8-2 12-1 18 1 4 5 4 4 8-1 5-10 5-13-1-1 7-11 8-15 2-4 6-14 5-15-2-3 6-12 6-13 1-1-4 3-4 4-8 1-6-1-10-1-18C7 15 16 4 32 4Z" fill={p.body} />
        <Spots at={[[19, 14], [25, 10.5], [47, 19]]} r={2.2} fill={p.light} />
        <circle cx="17.500" cy="38" r="3.200" fill="#ff8fc2" opacity=".75" /><circle cx="46.500" cy="38" r="3.200" fill="#ff8fc2" opacity=".75" />
      </>
    ),
    front: () => <path d="M27.500 38.500q4.500 4.500 9 0" stroke={dark} strokeWidth="2.200" strokeLinecap="round" fill="none" />,
    eyes: [31, 10.5, 4.6],
  },
  turtle: {
    back: (p) => (
      <>
        <path d="M32 4c18 0 29 13 29 34 0 5-3 7-7 7H10c-4 0-7-2-7-7C3 17 14 4 32 4Z" fill={p.deep} />
        <path d="m32 8 9 6-3 10H26l-3-10ZM17 16l5 11-7 9-8-2c1-7 4-13 10-18ZM47 16l-5 11 7 9 8-2c-1-7-4-13-10-18Z" fill={p.body} opacity=".5" />
        <path d="M32 21c13 0 21 8 21 19.500S45 60 32 60s-21-8-21-19.500S19 21 32 21Z" fill={p.light} />
      </>
    ),
    front: () => <path d="M25.500 46.500q6.500 6 13 0" stroke={dark} strokeWidth="2.200" strokeLinecap="round" fill="none" />,
    eyes: [37.5, 10.5, 3.9],
  },
};

function Eyes({ at: [y, gap, r], mood }: { at: Animal["eyes"]; mood: Mood }) {
  if (mood === "failed")
    return <g stroke={dark} strokeWidth="2.600" strokeLinecap="round">{[-1, 1].map((s) => <path key={s} d={`M${32 + s * gap - r} ${y - r}l${2 * r} ${2 * r}m0 ${-2 * r}l${-2 * r} ${2 * r}`} />)}</g>;
  const size = mood === "asking" ? r * 1.2 : r;
  return (
    <g className="eyes">
      {[-1, 1].map((s) => (
        <g key={s}><circle cx={32 + s * gap} cy={y} r={size} fill={dark} /><circle cx={32 + s * gap + size * 0.32} cy={y - size * 0.35} r={size * 0.34} fill="#fff" /></g>
      ))}
    </g>
  );
}

const crack = "l7-7 7 7 7-7 8 7 7-7 7 7 7-7";
const freckles: [number, number][] = [[20, 24], [40, 15], [44, 27], [28, 10]];

/**
 * An AI teammate. Its role decides which animal it is and its colour.
 * With `egg` it starts as an egg, and hatches once `hatched` is true.
 */
export function Hatchling({ role, size = 36, mood = "idle", egg = false, hatched = true, className = "" }: {
  role?: Pick<Role, "id" | "look" | "color">; size?: number; mood?: Mood; egg?: boolean; hatched?: boolean; className?: string;
}) {
  const id = useId();
  const c = hues[role?.color ?? ""] ?? hues.amber!;
  const a = animals[role?.look ?? ""] ?? animals.chick!;
  const mix = (other: string, part: number) => `color-mix(in oklab, ${c}, ${other} ${part}%)`;
  const paint = { body: `url(#${id}b)`, deep: mix("black", 30), light: mix("white", 42) };
  // Teammates blink, but never all at once.
  const wait = ((role?.id ?? "").length * 1.7) % 5;
  return (
    <svg viewBox="0 0 64 64" width={size} height={size} aria-hidden className={`hatchling ${mood} ${egg ? "egg" : ""} ${hatched ? "hatched" : ""} shrink-0 overflow-visible ${className}`} style={{ "--wait": `-${wait}s` } as React.CSSProperties}>
      <defs>
        <radialGradient id={`${id}b`} cx=".35" cy=".2" r=".95"><stop offset="0" style={{ stopColor: mix("white", 32) }} /><stop offset=".45" style={{ stopColor: c }} /><stop offset="1" style={{ stopColor: mix("black", 22) }} /></radialGradient>
        {egg && <radialGradient id={`${id}s`} cx=".35" cy=".15" r="1"><stop offset="0" stopColor="#fffaf0" /><stop offset="1" stopColor="#d9cbb0" /></radialGradient>}
        {egg && <clipPath id={`${id}t`}><path d="M-2-10H66V34H57l-7 7-7-7-7 7-8-7-7 7-7-7-7 7H-2Z" /></clipPath>}
      </defs>
      <g className="animal"><g className="head">{a.back(paint)}<Eyes at={a.eyes} mood={mood} />{a.front?.(paint)}</g></g>
      {egg && (
        <>
          <path className="shell" d={`M7 41${crack}C57 54 47 63 32 63S7 54 7 41Z`} fill={`url(#${id}s)`} />
          <g className="cap"><g clipPath={`url(#${id}t)`}><path d="M32 0c14 0 25 20 25 38 0 15-10 25-25 25S7 53 7 38C7 20 18 0 32 0Z" fill={`url(#${id}s)`} /><Spots at={freckles} r={3} fill={c} /></g></g>
        </>
      )}
    </svg>
  );
}

/** Our own mark: something looking out of an egg. */
export function Mark({ size = 30 }: { size?: number }) {
  return (
    <svg viewBox="0 0 64 64" width={size} height={size} aria-hidden className="hatchling hatched shrink-0">
      <path d="M32 2c14 0 24 18 24 34 0 16-10 26-24 26S8 52 8 36C8 20 18 2 32 2Z" fill="#ffc53d" />
      <path d="M8 31l8-8 8 8 8-8 8 8 8-8 8 8v11l-8 8-8-8-8 8-8-8-8 8-8-8Z" fill="#0a0a0b" />
      <g className="eyes" fill="#fff"><circle cx="24" cy="36.500" r="5" /><circle cx="40" cy="36.500" r="5" /></g>
    </svg>
  );
}
