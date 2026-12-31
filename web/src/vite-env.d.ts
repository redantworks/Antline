/// <reference types="vite/client" />

type ThemeChoice = "light" | "dark" | "system";

/** Set by public/theme.js. */
interface Window {
  antlineTheme: { get: () => ThemeChoice; set: (choice: ThemeChoice) => void };
}
