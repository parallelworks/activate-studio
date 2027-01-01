import type { ITheme } from '@xterm/xterm'

/** How the terminal looks: the page's own theme, or one of its own. */
export type TermThemeChoice = 'studio' | 'dark' | 'light'
export type TermLook = 'dark' | 'light'

/** The look a choice gives on a page painted in pageTheme. */
export function termLook(choice: TermThemeChoice, pageTheme: TermLook): TermLook {
  return choice === 'studio' ? pageTheme : choice
}

/** xterm's colors for each look. Each background is the panel's own
 *  (--theme-panel-bg under .terminal-panel.theme-dark and .theme-light in
 *  styles.css), and the body text and every color a program writes text in
 *  reads at 4.5:1 or better on it, except black on dark: programs paint
 *  backgrounds in it, and a black as light as that would not read as black
 *  (web/test/terminalPalettes.test.ts). The light palette's white and
 *  brightWhite are greys dark enough to read, so text a program writes in
 *  white stays readable on the light background. The cursor is the page's
 *  accent where the host has one (Terminal.tsx). */
export const PALETTES: Record<TermLook, ITheme> = {
  dark: {
    background: '#16181d',
    foreground: '#e8e8e6',
    cursor: '#e8e8e6',
    cursorAccent: '#16181d',
    selectionBackground: 'rgba(143, 179, 217, 0.32)',
    black: '#3b4252',
    red: '#c26871',
    green: '#a3be8c',
    yellow: '#ebcb8b',
    blue: '#81a1c1',
    magenta: '#b48ead',
    cyan: '#88c0d0',
    white: '#e5e9f0',
    brightBlack: '#78859e',
    brightRed: '#d08770',
    brightGreen: '#b8d68a',
    brightYellow: '#f0d39b',
    brightBlue: '#8fb3d9',
    brightMagenta: '#c9a3c7',
    brightCyan: '#8fbcbb',
    brightWhite: '#eceff4',
  },
  light: {
    background: '#fbfbfa',
    foreground: '#24262b',
    cursor: '#24262b',
    cursorAccent: '#fbfbfa',
    selectionBackground: 'rgba(43, 95, 168, 0.22)',
    black: '#24262b',
    red: '#a3353c',
    green: '#2f7a3e',
    yellow: '#7a5a00',
    blue: '#2b5fa8',
    magenta: '#7d3d7d',
    cyan: '#1f6f74',
    white: '#6b6e74',
    brightBlack: '#5b5f66',
    brightRed: '#c04a52',
    brightGreen: '#358145',
    brightYellow: '#8f6b00',
    brightBlue: '#3773c3',
    brightMagenta: '#9a559a',
    brightCyan: '#2a7b81',
    brightWhite: '#3c3f45',
  },
}

/** The 16 colors a program names, in their order. */
export const ANSI_NAMES = [
  'black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white',
  'brightBlack', 'brightRed', 'brightGreen', 'brightYellow', 'brightBlue', 'brightMagenta', 'brightCyan', 'brightWhite',
] as const

/** The report a program asked for with mode 2031 or CSI ? 996 n: 1 for
 *  dark, 2 for light. */
export function schemeReport(look: TermLook): string {
  return `\x1b[?997;${look === 'dark' ? 1 : 2}n`
}
