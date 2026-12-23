/**
 * Cloned from Shade-DS components/Core/Input.tsx, MIT, Shifat Masud
 * @license
 * SPDX-License-Identifier: Apache-2.0
 *
 * STARFALL ADAPTATION NOTE (exact code + dependencies, 2026-12-22):
 * - Imports adapted to ./sub-components/theme-shim and ../../services/soundService
 *   (exact Shade-DS Theme.tsx tokens + sound service, already in Starfall).
 * - label optional (Starfall rows already label; no duplicate uppercase label),
 *   plus placeholder/ariaLabel/autoComplete/onKeyDown/wrapperStyle passthrough.
 * - Exact focus glow, getBorder1px resting border, typing/press/release
 *   sounds, Height.M, Body.M unchanged. Callers pass Surface[2] fill +
 *   Radius.L via upstream style prop so the field reads on Starfall's
 *   white settings surface (upstream Surface[1]/Radius.S defaults kept).
 */
import React from 'react';
import { useTheme } from './sub-components/theme-shim';
import { playSound, playTypingSound } from '../../services/soundService';

interface InputProps {
  label?: string;
  value: string;
  onChange: (e: React.ChangeEvent<HTMLInputElement>) => void;
  type?: string;
  style?: React.CSSProperties;
  wrapperStyle?: React.CSSProperties;
  placeholder?: string;
  ariaLabel?: string;
  autoComplete?: string;
  onKeyDown?: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}

const Input: React.FC<InputProps> = ({ label, value, onChange, type = 'text', style, wrapperStyle, placeholder, ariaLabel, autoComplete, onKeyDown }) => {
  const { theme } = useTheme();

  const baseInputStyle: React.CSSProperties = {
    width: '100%',
    height: theme.height['Height.M'],
    padding: `0 ${theme.space['Space.M']}`,
    borderRadius: theme.radius['Radius.S'],
    /* Shade-DS getBorder1px custom border. */
    ...theme.border.getBorder1px(theme.Color.Base.Surface[3]),
    backgroundColor: theme.Color.Base.Surface[1],
    color: theme.Color.Base.Content[1],
    ...theme.Type.Readable.Body.M,
    outline: 'none',
    transition: `box-shadow ${theme.time['Time.2x']} ease`,
  };

  return (
    <div style={wrapperStyle}>
      {label && (<label style={{ 
        ...theme.Type.Readable.Label.S, 
        textTransform: 'uppercase',
        letterSpacing: '0.05em',
        display: 'block', 
        marginBottom: theme.space['Space.XS'], 
        color: theme.Color.Base.Content[2],
        opacity: theme.opacity['Opacity.High']
      }}>
        {label}
      </label>)}
      <input
        type={type}
        value={value}
        placeholder={placeholder}
        aria-label={ariaLabel ?? label}
        autoComplete={autoComplete}
        onKeyDown={onKeyDown}
        onChange={(e) => {
          onChange(e);
          playTypingSound();
        }} 
        style={{ ...baseInputStyle, ...style }} 
        onFocus={(e) => {
          playSound('press');
          /* SHADE DSL REWRITE: focus shadow update. To undo: revert back to customTarget.style.borderColor */
          e.currentTarget.style.boxShadow = `0 0 1px 0px ${theme.Color.Base.Content[1]}, inset 0 0 1px 0px ${theme.Color.Base.Content[1]}`;
        }}
        onBlur={(e) => {
          playSound('release');
          /* SHADE DSL REWRITE: blur shadow reset. To undo: revert back to customTarget.style.borderColor */
          e.currentTarget.style.boxShadow = `0 0 1px 0px ${theme.Color.Base.Surface[3]}, inset 0 0 1px 0px ${theme.Color.Base.Surface[3]}`;
        }}
      />
    </div>
  );
};

let lastTickTime = 0;

export default Input;
