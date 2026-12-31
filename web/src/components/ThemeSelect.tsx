import { useState } from "react";
import { Monitor, Moon, Sun } from "lucide-react";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";

const THEMES = [
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
  { value: "system", label: "System", icon: Monitor },
] as const;

export function ThemeSelect() {
  const [theme, setTheme] = useState(() => window.antlineTheme.get());
  const current = THEMES.find((t) => t.value === theme) ?? THEMES[2];
  return (
    <Select
      value={theme}
      onValueChange={(value) => {
        const next = value as ThemeChoice;
        window.antlineTheme.set(next);
        setTheme(next);
      }}
    >
      <SelectTrigger aria-label={`Theme: ${current.label}`} className="w-auto shrink-0 gap-2 bg-card">
        <current.icon className="size-4" aria-hidden />
      </SelectTrigger>
      <SelectContent align="end">
        {THEMES.map((t) => (
          <SelectItem key={t.value} value={t.value}>
            {t.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
