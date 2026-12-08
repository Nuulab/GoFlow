// The only motion presets. Components never write their own springs or durations.
import type { Transition } from 'motion/react';

export const spring = {
  snap: { type: 'spring', visualDuration: 0.18, bounce: 0 },
  enter: { type: 'spring', visualDuration: 0.24, bounce: 0.15 },
  settle: { type: 'spring', visualDuration: 0.28, bounce: 0 },
  travel: { type: 'spring', visualDuration: 0.36, bounce: 0.08 },
  gauge: { type: 'spring', visualDuration: 0.6, bounce: 0 },
} satisfies Record<string, Transition>;

export const tween = {
  draw: { duration: 0.24, ease: [0.2, 0, 0, 1] },
  shake: { duration: 0.36, ease: 'linear', times: [0, 0.2, 0.4, 0.6, 0.8, 1] },
  line: { duration: 0.12, ease: [0, 0, 0.2, 1] },
} satisfies Record<string, Transition>;

/** Rows entering lists: opacity and a 6px slide. */
export const rowEnter = {
  initial: { opacity: 0, y: 6 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, height: 0 },
  transition: spring.snap,
} as const;
