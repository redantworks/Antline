import animate from "tailwindcss-animate";

// Every colour is a token from src/index.css, so both themes stay in one place.
const c = (name) => `hsl(var(--${name}) / <alpha-value>)`;

/** @type {import('tailwindcss').Config} */
export default {
  darkMode: "class",
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      colors: {
        background: c("background"),
        foreground: c("foreground"),
        card: { DEFAULT: c("card"), foreground: c("foreground") },
        popover: { DEFAULT: c("card"), foreground: c("foreground") },
        muted: { DEFAULT: c("muted"), foreground: c("muted-foreground") },
        accent: { DEFAULT: c("muted"), foreground: c("foreground") },
        secondary: { DEFAULT: c("muted"), foreground: c("foreground") },
        primary: { DEFAULT: c("primary"), foreground: c("primary-foreground") },
        destructive: { DEFAULT: c("destructive"), foreground: c("destructive-foreground") },
        brand: { DEFAULT: c("brand"), soft: c("brand-soft"), ink: c("brand-ink") },
        border: c("border"),
        input: c("input"),
        ring: c("ring"),
        "on-tone": c("on-tone"),
        todo: { DEFAULT: c("todo"), soft: c("todo-soft"), ink: c("todo-ink") },
        progress: { DEFAULT: c("progress"), soft: c("progress-soft"), ink: c("progress-ink") },
        review: { DEFAULT: c("review"), soft: c("review-soft"), ink: c("review-ink") },
        needs: { DEFAULT: c("needs"), soft: c("needs-soft"), ink: c("needs-ink") },
        done: { DEFAULT: c("done"), soft: c("done-soft"), ink: c("done-ink") },
        agent: { DEFAULT: c("agent"), soft: c("agent-soft"), ink: c("agent-ink") },
      },
      boxShadow: {
        lift: "0 1px 1px hsl(var(--shadow) / 0.25), 0 0 1px hsl(var(--shadow) / 0.3)",
        "lift-hover": "0 3px 5px -1px hsl(var(--shadow) / 0.25), 0 0 1px hsl(var(--shadow) / 0.3)",
      },
      borderRadius: {
        lg: "var(--radius)",
        md: "calc(var(--radius) - 2px)",
        sm: "calc(var(--radius) - 4px)",
      },
    },
  },
  plugins: [animate],
};
