/**
 * Cloned from Shade-DS components/Core/Toggle.tsx, MIT, Shifat Masud
 * @license
 * SPDX-License-Identifier: Apache-2.0
 *
 * STARFALL ADAPTATION NOTE (exact code + dependencies, 2026-12-22):
 * - Imports adapted to ./sub-components/theme-shim and ../../services/soundService
 *   (exact Shade-DS Theme.tsx tokens + sound service, already in Starfall).
 * - Monochrome only (Shifat's pick): active track uses Base.Content[1]
 *   instead of upstream purple Active.Content[1]. Nothing else recolored.
 * - Optional label (SwitchRow already renders label/description/state),
 *   disabled, and switch semantics (role/aria-checked/keyboard) on the track;
 *   upstream geometry, springs, clip reveal, stretch and sound unchanged.
 */
import React, { useEffect } from 'react';
import { motion, useMotionValue, useSpring, useTransform, AnimatePresence } from 'framer-motion';
import { useTheme } from './sub-components/theme-shim';
import { playSound } from '../../services/soundService';
import { shadeMorphTransition } from '../../theme';

interface ToggleProps {
  label?: string;
  ariaLabel?: string;
  isOn: boolean;
  disabled?: boolean;
  onToggle: () => void;
}

const Toggle: React.FC<ToggleProps> = ({ label, ariaLabel, isOn, disabled, onToggle }) => {
  const { theme } = useTheme();

  const activeColor = theme.Color.Base.Content[1];

  // Thumb travel = exact Space.L token (track Space.3XL - thumb Space.L
     // - Space.XS padding each side); never a raw spacing number.
  const travel = Number.parseInt(theme.space['Space.L'], 10);
  const motionX = useMotionValue(isOn ? travel : 0);
  const springX = useSpring(motionX, { stiffness: 220, damping: 22, mass: 1 });

  useEffect(() => {
    motionX.set(isOn ? travel : 0);
  }, [isOn, motionX, travel]);

  const clampedX = useTransform(springX, v => Math.min(travel, Math.max(0, v)));
  const scaleX = useTransform(clampedX, [0, travel / 2, travel], [1, 1.75, 1]);

  const trackStyle: React.CSSProperties = {
    width: theme.space['Space.3XL'],
    height: theme.space['Space.XL'],
    borderRadius: theme.radius['Radius.Full'],
    display: 'flex',
    alignItems: 'center',
    padding: theme.space['Space.XS'],
    cursor: disabled ? 'not-allowed' : 'pointer',
    flexShrink: 0,
    position: 'relative',
    overflow: 'hidden',
    backgroundColor: theme.Color.Base.Surface[3],
    boxSizing: 'border-box',
    opacity: disabled ? theme.opacity['Opacity.Disabled'] : undefined,
  };

  const thumbStyle: React.CSSProperties = {
    width: theme.space['Space.L'],
    height: theme.space['Space.L'],
    borderRadius: theme.radius['Radius.Full'],
    backgroundColor: theme.Color.Base.Surface[1],
    boxShadow: theme.effects['Effect.Shadow.Drop.1'],
    position: 'relative',
    zIndex: 2,
  };

  const activate = () => {
    if (disabled) return;
    playSound('toggle');
    onToggle();
  };

  const track = (
    <motion.div
      role="switch"
      aria-checked={isOn}
      aria-label={ariaLabel ?? label}
      aria-disabled={disabled || undefined}
      tabIndex={disabled ? -1 : 0}
      style={trackStyle}
      onClick={(e) => {
        e.stopPropagation();
        activate();
      }}
      onKeyDown={(e) => {
        if (e.key === ' ' || e.key === 'Enter') {
          e.preventDefault();
          e.stopPropagation();
          activate();
        }
      }}
    >
      <AnimatePresence mode="popLayout">
        {isOn && (
          <motion.div
            key="active-bg"
            initial={{ clipPath: 'inset(0 100% 0 0)' }}
            animate={{ clipPath: 'inset(0 0% 0 0)' }}
            exit={{ clipPath: 'inset(0 0 0 100%)' }}
            transition={{ type: 'spring', stiffness: 200, damping: 22 }}
            style={{
              position: 'absolute',
              inset: 0,
              backgroundColor: activeColor,
              zIndex: 1,
            }}
          />
        )}
      </AnimatePresence>
      <motion.div
        layout="size"
        transition={{ type: 'spring', stiffness: 220, damping: 22 }}
        style={{
          ...thumbStyle,
          x: clampedX,
          scaleX,
          originX: 0.5,
          originY: 0.5
        }}
      />
    </motion.div>
  );

  // 48x48 touch target (Space.5XL) around the exact Shade track:
  // geometry/look unchanged, hit area meets the button floor.
  const hitArea = (
    <motion.div layout transition={shadeMorphTransition} onClick={() => activate()} style={{ minWidth: theme.space['Space.5XL'], minHeight: theme.space['Space.5XL'], display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0, cursor: disabled ? 'not-allowed' : 'pointer' }}>
      {track}
    </motion.div>
  );

  if (!label) return hitArea;

  return (
    <motion.div layout transition={shadeMorphTransition} style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', width: '100%' }}>
      <label style={{ ...theme.Type.Readable.Label.S, color: theme.Color.Base.Content[2] }}>
        {label}
      </label>
      {hitArea}
    </motion.div>
  );
};

export default Toggle;
