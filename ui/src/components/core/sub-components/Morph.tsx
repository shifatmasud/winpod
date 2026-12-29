/**
 * Morph layout propagation (Shifat 2026-12-29): EVERY layout size /
 * position change morphs, no jumpcuts, in every pod — this file is
 * byte-identical in WinPod and BrowserPod (DroidPod reuses it too).
 *
 * Mechanism = Framer Motion native layout propagation, nested both
 * directions:
 * - MorphRoot: one LayoutGroup around the whole shell, so layoutId
 *   pills (SegmentedTab) and layout morphs share one namespace.
 * - MorphDiv / MorphSection / MorphHeader: `layout` — the block
 *   morphs its own size/position, and because children carry
 *   `layout` too (Button, Toggle, SegmentedTab, nested Morph*),
 *   children counter-morph instead of distorting while ancestors
 *   and siblings glide to their new place. A child expanding
 *   therefore morphs its card, the cards below it, and everything
 *   inside it, in both directions.
 * - MorphExpand / MorphPresence: AnimatePresence + height
 *   0 <-> auto for disclosures and conditional panels. Real height
 *   animation (never scale, never fade): ancestors grow/shrink
 *   frame by frame and siblings reflow smoothly instead of
 *   jumping. Overflow clips only while animating, then releases
 *   so StateLayer hover growth is never cut off at rest.
 * - MorphPageSwap: whole page replacement, one page at a time
 *   (mode="wait" height collapse/expand, never double opaque pages).
 * - MorphRow: list rows that enter/leave (clients, activity) —
 *   height morph in/out plus `layout`, so the rows around them
 *   glide instead of snapping. Wrap the list in AnimatePresence
 *   initial={false} so first paint never animates.
 *
 * Zero fade / opacity animation anywhere (Shifat 2026-12-27/29):
 * height, position and size only, fully opaque throughout.
 * One shared transition token: stateLayerGrowTransition (DroidPod
 * motion.ts, Time.3x = 300ms, easeOut) — the same duration/ease as the
 * StateLayer grow, so hover pill and layout morph move as one
 * language. Reduced motion collapses every morph to instant.
 */
import React, { useLayoutEffect, useRef, useState } from 'react';
import { AnimatePresence, LayoutGroup, motion, useReducedMotion } from 'framer-motion';
import { stateLayerGrowTransition } from '../../../motion';

type MorphProps = {
  children?: React.ReactNode;
  style?: React.CSSProperties;
  className?: string;
  id?: string;
  role?: string;
  'aria-label'?: string;
};

const useMorphTransition = () => {
  const reducedMotion = useReducedMotion();
  return reducedMotion ? { duration: 0 } : stateLayerGrowTransition;
};

/** One LayoutGroup for the whole shell (nested layout propagation). */
export const MorphRoot: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <LayoutGroup id="pod-morph">{children}</LayoutGroup>
);

/** Layout-morphing block: size + position, children counter-morph. */
export const MorphDiv: React.FC<MorphProps> = ({ children, style, ...rest }) => (
  <motion.div layout transition={useMorphTransition()} style={{ minWidth: 0, ...style }} {...rest}>
    {children}
  </motion.div>
);

/** Layout-morphing card/banner section (same morph as MorphDiv). */
export const MorphSection: React.FC<MorphProps> = ({ children, style, ...rest }) => (
  <motion.section layout transition={useMorphTransition()} style={{ minWidth: 0, ...style }} {...rest}>
    {children}
  </motion.section>
);

/** Layout-morphing header: glides if anything above/below resizes. */
export const MorphHeader: React.FC<MorphProps> = ({ children, style, ...rest }) => (
  <motion.header layout transition={useMorphTransition()} style={{ minWidth: 0, ...style }} {...rest}>
    {children}
  </motion.header>
);

/**
 * Disclosure / conditional panel morph: height 0 <-> auto via
 * AnimatePresence, fully opaque, clipped only while animating.
 * Stack two of these (summary open={!x} + content open={x}) and
 * the swap morphs as one continuous height change.
 */
export const MorphExpand: React.FC<{
  open: boolean;
  children?: React.ReactNode;
  style?: React.CSSProperties;
  /** Grid gap around this item: absorbed while collapsing so the
   * gap itself never jumpcuts when the item finally unmounts. */
  collapseGap?: number;
}> = ({ open, children, style, collapseGap = 0 }) => {
  const transition = useMorphTransition();
  const [settled, setSettled] = useState(true);
  const first = useRef(true);
  // Freeze the last open content for the exit: callers often clear
  // the very text/flag that closes the panel (notice text, step
  // detail), and collapsing an already-empty box would jumpcut.
  const frozen = useRef(children);
  if (open) frozen.current = children;
  useLayoutEffect(() => {
    if (first.current) { first.current = false; return; }
    setSettled(false);
  }, [open ]);
  return (
    <AnimatePresence initial={false}>
      {open && (
        <motion.div
          key="morph-expand"
          initial={{ height: 0, marginBottom: -collapseGap }}
          animate={{ height: 'auto', marginBottom: 0 }}
          exit={{ height: 0, marginBottom: -collapseGap }}
          transition={transition}
          onAnimationComplete={() => { if (open) setSettled(true); }}
          style={{ minWidth: 0, ...style, overflow: settled && open ? 'visible' : 'hidden', pointerEvents: open ? undefined : 'none' }}
        >
          {open ? children : frozen.current}
        </motion.div>
      )}
    </AnimatePresence>
  );
};

/** Conditional block appearing/leaving (notice, alert, panels). */
export const MorphPresence = MorphExpand;

/**
 * List row entering/leaving: height morph + layout glide for the
 * rows around it. Parent wraps rows in AnimatePresence
 * initial={false}; each row keeps its stable key.
 */
export const MorphRow: React.FC<MorphProps & { collapseGap?: number }> = ({ children, style, collapseGap = 0, ...rest }) => {
  const transition = useMorphTransition();
  // Clip only while height animates; at rest overflow releases so
  // negative-margin text actions (Revoke) and StateLayer growth
  // are never cut off by the row box.
  const [settled, setSettled] = useState(true);
  return (
    <motion.div
      layout
      initial={{ height: 0, marginBottom: -collapseGap }}
      animate={{ height: 'auto', marginBottom: 0 }}
      exit={{ height: 0, marginBottom: -collapseGap }}
      transition={transition}
      onAnimationStart={() => setSettled(false)}
      onAnimationComplete={() => setSettled(true)}
      style={{ minWidth: 0, overflow: settled ? 'visible' : 'hidden', ...style }}
      {...rest}
    >
      {children}
    </motion.div>
  );
};


/**
 * Whole page/view swap (Home <-> Settings, setup <-> home): exactly
 * ONE page mounted at any frame. A plain conditional swap jumpcuts
 * (measured: 1-4 distinct document heights across the tab click);
 * popLayout/sync would keep both pages fully opaque passing through
 * each other under zero fade. `mode="wait"` is sequential by
 * construction: old page height collapses in flow, unmounts, new
 * page height expands — ancestors/siblings morph frame by frame,
 * constant opacity, no overlap, no jumpcut. First mount instant.
 * Mirrors Shade-DS Core MorphPageSwap / DroidPod MorphSwap.
 */
export const MorphPageSwap: React.FC<{
  activeKey: string;
  /** Inner page stack style (grid + card gap from Shade tokens). */
  style?: React.CSSProperties;
  children?: React.ReactNode;
}> = ({ activeKey, style, children }) => {
  const transition = useMorphTransition();
  const [settledKey, setSettledKey] = useState(activeKey);
  return (
    <AnimatePresence initial={false} mode="wait">
      <motion.div
        key={activeKey}
        data-morph-page={activeKey}
        initial={{ height: 0 }}
        animate={{ height: 'auto' }}
        exit={{ height: 0 }}
        transition={transition}
        onAnimationComplete={() => setSettledKey(activeKey)}
        style={{ minWidth: 0, overflow: settledKey === activeKey ? 'visible' : 'hidden' }}
      >
        <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', minWidth: 0, ...style }}>
          {children}
        </div>
      </motion.div>
    </AnimatePresence>
  );
};

export { AnimatePresence };
