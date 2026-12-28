/**
 * Cloned from Shade-DS components/Core/SegmentedTab.tsx, MIT, Shifat Masud
 * @license
 * SPDX-License-Identifier: Apache-2.0
 *
 * STARFALL ADAPTATION NOTE (exact code + dependencies, 2026-12-22):
 * - Imports adapted to ./sub-components/theme-shim and ../../services/soundService
 *   (exact Shade-DS Theme.tsx tokens + sound service, already in Starfall).
 * - Plain CSS borders replaced with Theme.tsx custom getBorder1px technique
 *   (standing rule: no CSS borders, Theme.tsx custom ones only).
 * - Optional `layoutId` prop; default is useId-namespaced
 *   (`segmented-tab-active-${instanceId}`, upstream Shade-DS pattern) so
 *   multiple groups on one page never share one sliding pill.
 * - Optional `nested` prop: when the tab sits inside a Surface[2] card,
 *   the track steps one Shade surface level deeper (Surface[3]) so the
 *   container stays visible in light mode; active pill stays Surface[1].
 *   Tokens only, no hardcoded colors.
 * - type="button", aria-pressed, keyboard activation (click detail 0), and
 *   Height.M (44px) touch height; upstream geometry/motion/sound unchanged.
 */
import React, { useId, useRef } from 'react';
import { motion } from 'framer-motion';
import { useTheme } from './sub-components/theme-shim';
import { playSound } from '../../services/soundService';
import { STATE_LAYER_GROW_TRANSITION } from './sub-components/StateLayer';
import { shadeMorphTransition } from '../../theme';

interface SegmentedTabProps {
  tabs: { id: string; title: string; icon?: React.ReactNode }[];
  activeTab: string;
  onTabClick: (id: string) => void;
  layoutId?: string;
  ariaLabel?: string;
  nested?: boolean;
}

const SegmentedTab: React.FC<SegmentedTabProps> = ({ tabs, activeTab, onTabClick, layoutId, ariaLabel, nested = false }) => {
  const { theme } = useTheme();
  const instanceId = useId();
  const pillLayoutId = layoutId ?? `segmented-tab-active-${instanceId}`;
  const scrubbingRef = useRef(false);
  // Columns touch scrub: drag across columns, active pill follows;
  // scroll blocked while scrubbing (touch-action none on container).
  const scrubTo = (x: number, y: number) => {
    const el = document.elementFromPoint(x, y) as HTMLElement | null;
    const btn = el?.closest?.('[data-segmented-tab]') as HTMLElement | null;
    const id = btn?.getAttribute('data-segmented-tab');
    if (id && id !== activeTab) { playSound('tick'); onTabClick(id); }
  };

  return (
    <motion.div layout transition={shadeMorphTransition} role="group" aria-label={ariaLabel}
      onPointerDown={(e) => { if (e.pointerType === 'touch') scrubbingRef.current = true; }}
      onPointerMove={(e) => { if (e.pointerType === 'touch' && scrubbingRef.current) scrubTo(e.clientX, e.clientY); }}
      onPointerUp={() => { scrubbingRef.current = false; }}
      onPointerCancel={() => { scrubbingRef.current = false; }}
      style={{ touchAction: 'none',
      display: 'flex',
      width: '100%',
      padding: theme.space['Space.2XS'],
      backgroundColor: nested ? theme.Color.Base.Surface[3] : theme.Color.Base.Surface[2],
      borderRadius: theme.radius['Radius.M'],
      ...theme.border.getBorder1px(nested ? theme.Color.Base.Surface[2] : theme.Color.Base.Surface[3]),
      position: 'relative',
      gap: theme.space['Space.2XS'],
      boxSizing: 'border-box',
    }}>
      {tabs.map((tab) => {
        const isActive = activeTab === tab.id;
        return (
          <button
            key={tab.id}
            type="button"
            aria-pressed={isActive}
            data-segmented-tab={tab.id}
            onPointerDown={(e) => {
              e.preventDefault();
              playSound('tick');
              onTabClick(tab.id);
            }}
            onClick={(e) => {
              // Keyboard activation only; pointer already handled above.
              if (e.detail === 0) {
                playSound('tick');
                onTabClick(tab.id);
              }
            }}
            style={{
              flex: 1,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: theme.space['Space.S'],
              minHeight: theme.space['Space.5XL'],
              minWidth: theme.space['Space.5XL'],
              padding: `${theme.space['Space.S']} ${theme.space['Space.L']}`,
              backgroundColor: 'transparent',
              borderStyle: 'none', borderWidth: 0,
              color: isActive ? theme.Color.Base.Content[1] : theme.Color.Base.Content[2],
              cursor: 'pointer',
              position: 'relative',
              zIndex: 1,
              ...theme.Type.Readable.Label.S,
              transition: `color ${theme.time['Time.3x']} ease-out`,
              outline: 'none',
              whiteSpace: 'nowrap',
            }}
          >
            {isActive && (
              <motion.div
                layoutId={pillLayoutId}
                style={{
                  position: 'absolute',
                  inset: 0,
                  backgroundColor: theme.Color.Base.Surface[1],
                  borderRadius: `calc(${theme.radius['Radius.M']} - ${theme.space['Space.2XS']})`,
                  borderStyle: 'none', borderWidth: 0,
                  boxShadow: `${theme.effects['Effect.Shadow.Drop.1']}, ${theme.border.getBorder1px(theme.Color.Base.Surface[3]).boxShadow}`,
                  zIndex: -1,
                }}
                transition={STATE_LAYER_GROW_TRANSITION}
              />
            )}
            <span style={{ display: 'flex', alignItems: 'center', gap: theme.space['Space.S'] }}>
              {tab.icon}
              {tab.title}
            </span>
          </button>
        );
      })}
    </motion.div>
  );
};

export default SegmentedTab;
