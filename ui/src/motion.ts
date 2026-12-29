/**
 * DroidPod is the design system for WinPod (Shifat 2026-12-29).
 * Motion values reused exact from DroidPod shared/motion.ts (Starfall origin) — never
 * re-declare easing/spring/duration values in components.
 */
import { shadeTokens } from './theme';

export const gentleSpring = { type: 'spring', stiffness: 260, damping: 26, mass: 0.9 } as const;
export const easeOutBack = [0.34, 1.56, 0.64, 1] as const;
export const easeInBack = [0.36, 0, 0.66, -0.56] as const;
export const easeOutBackSoft = [0.34, 1.25, 0.64, 1] as const;
export const easeInBackSoft = [0.36, 0, 0.66, -0.25] as const;
export const easeOut = [0.22, 1, 0.36, 1] as const;
export const easeIn = [0.4, 0, 1, 1] as const;
export const easeCheck = [0.16, 1, 0.3, 1] as const;
export const stateLayerGrowTransition = { duration: shadeTokens.Time['3x'] / 1000, ease: easeOut } as const;
export const stateLayerShrinkTransition = { duration: shadeTokens.Time['3x'] / 1000, ease: easeIn } as const;
export const accordionOpenTransition = { height: { duration: shadeTokens.Time['3x'] / 1000, ease: easeOutBackSoft } } as const;
export const accordionCloseTransition = { height: { duration: shadeTokens.Time.Subtle[2] / 1000, ease: easeInBackSoft } } as const;
/** Starfall Button/SegmentedTab click+glide spring, exact. */
export const buttonSpring = { type: 'spring', stiffness: 400, damping: 30 } as const;
export const layoutTransition = gentleSpring;
