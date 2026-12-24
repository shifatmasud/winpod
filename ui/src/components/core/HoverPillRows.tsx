/**
 * Row hover = one free Button StateLayer background that moves
 * smoothly between rows (Shifat 2026-12-22: "Use Button state layer
 * for every hover" + "Hover pill free bg layer moves smooth, not
 * per-row retrigger" + "Same state layer grows shrinks").
 * Exactly one layer per container: it never remounts per row, so
 * moving row to row moves the same layer instead of fading a new
 * one in. Enter grows it (ease-out), leave shrinks it (ease-in),
 * row-to-row move is ease-out — same layer, Time.3x = 300ms each,
 * reusing the exact Button StateLayer transitions.
 * Look/motion = exact Button StateLayer (Shifat 2026-12-23): a
 * circle grows from the pointer to hypot(w,h)*2 and shrinks back
 * to the pointer, Content 1 at constant Opacity.Hover. No fade,
 * no blur, no scale — grow/shrink only, like the Button.
 * Touch scrub: drag over rows moves the same layer, lift/leave/
 * scroll-cancel shrinks it, tap opens, drag never navigates,
 * vertical scroll never blocked (passive, no preventDefault).
 */
import React, { createContext, useContext, useRef, useState } from 'react';
import { motion, useMotionValue, useReducedMotion, useTransform } from 'framer-motion';
import { useTheme } from './sub-components/theme-shim';
import { shadeTokens } from '../../theme';
import { STATE_LAYER_GROW_TRANSITION, STATE_LAYER_SHRINK_TRANSITION } from './sub-components/StateLayer';
import { beginScrub, moveScrub, endScrubSuppressesClick, suppressNextClick, type ScrubState } from '../../touch-scrub';

interface HoverPillRowsProps {
  as?: 'div' | 'ul' | 'nav';
  className?: string;
  role?: string;
  'aria-label'?: string;
  pillRadius?: string | number;
  /** Sidebar/selectors: scroll blocked while scrubbing (touch-action none). */
  scrubBlocksScroll?: boolean;
  children: React.ReactNode;
}

interface Rect { top: number; left: number; width: number; height: number; radius: string }


interface HoverLayer {
  handlers: Record<string, (e: never) => void>;
  layer: React.ReactNode;
}

// One shared layer for grouped lists (Settings): nested HoverPillRows
// delegate to the group, so the same StateLayer moves group to group
// instead of dying and retriggering at every group boundary.
const HoverLayerContext = createContext<HoverLayer | null>(null);

function useHoverLayer(pillRadius?: string | number): HoverLayer & { containerRef: React.RefObject<HTMLElement | null> } {
  const { theme } = useTheme();
  const reducedMotion = useReducedMotion();
  const containerRef = useRef<HTMLElement | null>(null);
  const [rect, setRect] = useState<Rect | null>(null);
  const [visible, setVisible] = useState(false);
  // Fresh layer per touch: grow always starts new at the new drag point.
  const [generation, setGeneration] = useState(0);
  const rowRef = useRef<HTMLElement | null>(null);
  const scrubRef = useRef<ScrubState | null>(null);
  const rectRef = useRef<Rect | null>(null);
  // Pointer in container coords; circle centre follows it exactly
  // like Button StateLayer (motion values, no re-render per move).
  const pointerX = useMotionValue(0);
  const pointerY = useMotionValue(0);
  const circleX = useTransform(pointerX, (v) => v - (rectRef.current?.left ?? 0));
  const circleY = useTransform(pointerY, (v) => v - (rectRef.current?.top ?? 0));
  const trackPointer = (clientX: number, clientY: number) => {
    const c = containerRef.current; if (!c) return;
    const cr = c.getBoundingClientRect();
    pointerX.set(clientX - cr.left + c.scrollLeft);
    pointerY.set(clientY - cr.top + c.scrollTop);
  };

  const measure = (el: HTMLElement): Rect => {
    const c = containerRef.current!;
    const cr = c.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    return {
      top: r.top - cr.top + c.scrollTop,
      left: r.left - cr.left + c.scrollLeft,
      width: r.width,
      height: r.height,
      radius: pillRadius != null ? String(pillRadius)
        : getComputedStyle(el).borderRadius || '0px',
    };
  };

  const handlePointerOver = (e: React.PointerEvent) => {
    if (e.pointerType !== 'mouse' && e.pointerType !== 'pen') return;
    const el = (e.target as HTMLElement).closest?.('[data-hover-row]') as HTMLElement | null;
    const next = el && containerRef.current?.contains(el) ? el : null;
    // Gap between rows: keep the same layer visible — hiding here
    // retriggered grow/shrink on every row crossing (frame RCA).
    if (!next) return;
    trackPointer(e.clientX, e.clientY);
    if (next !== rowRef.current) {
      rowRef.current = next;
      const r = measure(next); rectRef.current = r; setRect(r);
    }
    setVisible(true);
  };

  const handlePointerMove = (e: React.PointerEvent) => {
    if (e.pointerType === 'touch') { handleTouchMove(e); return; }
    if (e.pointerType !== 'mouse' && e.pointerType !== 'pen') return;
    trackPointer(e.clientX, e.clientY);
  };

  const leave = () => { setVisible(false); rowRef.current = null; };
  const handlePointerLeave = (e: React.PointerEvent) => {
    // Moving into another grouped list under the same layer is not a
    // leave: shrinking here retriggered grow at the next group.
    const next = e.relatedTarget as Node | null;
    if (next && containerRef.current?.contains(next)) return;
    leave();
  };

  const rowAt = (x: number, y: number): HTMLElement | null => {
    const el = document.elementFromPoint(x, y) as HTMLElement | null;
    const row = el?.closest?.('[data-hover-row]') as HTMLElement | null;
    return row && containerRef.current?.contains(row) ? row : null;
  };
  const showRow = (row: HTMLElement | null) => {
    if (!row) { leave(); return; }
    if (row !== rowRef.current) {
      rowRef.current = row;
      const r = measure(row); rectRef.current = r; setRect(r);
    }
    setVisible(true);
  };
  const handleTouchDown = (e: React.PointerEvent) => {
    if (e.pointerType !== 'touch') return;
    scrubRef.current = beginScrub(e.clientX, e.clientY);
    rowRef.current = null;
    setGeneration((g) => g + 1);
    trackPointer(e.clientX, e.clientY);
    showRow(rowAt(e.clientX, e.clientY));
  };
  const handleTouchMove = (e: React.PointerEvent) => {
    if (e.pointerType !== 'touch' || !scrubRef.current) return;
    scrubRef.current = moveScrub(scrubRef.current, e.clientX, e.clientY);
    trackPointer(e.clientX, e.clientY);
    if (scrubRef.current.scrubbing) showRow(rowAt(e.clientX, e.clientY));
  };
  const handleTouchEnd = (e: React.PointerEvent) => {
    if (e.pointerType !== 'touch') return;
    if (endScrubSuppressesClick(scrubRef.current)) suppressNextClick();
    scrubRef.current = null;
    leave(); // lift/leave/scroll-cancel restores (shrinks)
  };

  const layer = rect ? (
    <motion.span
      key={`hover-state-layer-${generation}`}
      aria-hidden="true"
      initial={false}
      animate={{
        top: rect.top, left: rect.left, width: rect.width, height: rect.height,
      }}
      transition={reducedMotion ? { duration: 0 } : {
        top: STATE_LAYER_GROW_TRANSITION, left: STATE_LAYER_GROW_TRANSITION,
        width: STATE_LAYER_GROW_TRANSITION, height: STATE_LAYER_GROW_TRANSITION,
      }}
      style={{
        position: 'absolute', zIndex: 0, pointerEvents: 'none',
        borderRadius: rect.radius, overflow: 'hidden',
      }}
    >
      {/* Exact Button StateLayer circle: grows from the pointer,
          shrinks back to it, constant Opacity.Hover. */}
      <motion.span
        initial={{ width: 0, height: 0 }}
        animate={{
          width: visible ? Math.hypot(rect.width, rect.height) * 2 : 0,
          height: visible ? Math.hypot(rect.width, rect.height) * 2 : 0,
        }}
        transition={reducedMotion ? { duration: 0 } : (visible ? STATE_LAYER_GROW_TRANSITION : STATE_LAYER_SHRINK_TRANSITION)}
        style={{
          position: 'absolute', left: circleX, top: circleY,
          x: '-50%', y: '-50%', borderRadius: shadeTokens.Radius.Full,
          pointerEvents: 'none',
          backgroundColor: theme.Color.Base.Content[1],
          opacity: shadeTokens.Opacity.Hover,
        }}
      />
    </motion.span>
  ) : null;

  return {
    containerRef,
    layer,
    handlers: {
      onPointerOver: handlePointerOver,
      onPointerLeave: handlePointerLeave,
      onPointerDown: handleTouchDown,
      onPointerMove: handlePointerMove,
      onPointerUp: handleTouchEnd,
      onPointerCancel: handleTouchEnd,
      onScrollCapture: () => leave(),
    },
  };
}

export const HoverLayerGroup: React.FC<{
  className?: string;
  pillRadius?: string | number;
  children: React.ReactNode;
}> = ({ className, pillRadius, children }) => {
  const shared = useContext(HoverLayerContext);
  const { containerRef, layer, handlers } = useHoverLayer(pillRadius);
  // Nested group delegates: still exactly one layer for all Settings.
  if (shared) return <div className={className} style={{ position: 'relative' }}>{children}</div>;
  return (
    <div ref={containerRef as React.RefObject<HTMLDivElement>} className={className}
      style={{ position: 'relative' }} {...handlers}>
      <HoverLayerContext.Provider value={{ layer: null, handlers }}>
        {layer}
        {children}
      </HoverLayerContext.Provider>
    </div>
  );
};

export const HoverPillRows: React.FC<HoverPillRowsProps> = ({
  as = 'div', className, role, 'aria-label': ariaLabel, pillRadius, scrubBlocksScroll, children,
}) => {
  const shared = useContext(HoverLayerContext);
  const own = useHoverLayer(pillRadius);
  return React.createElement(
    as,
    {
      ref: shared ? undefined : own.containerRef,
      className, role, 'aria-label': ariaLabel,
      style: { position: 'relative' as const, ...(scrubBlocksScroll ? { touchAction: 'none' as const } : {}) },
      ...(shared ? {} : own.handlers),
    },
    <>
      {shared ? null : own.layer}
      {children}
    </>,
  );
};

export default HoverPillRows;
