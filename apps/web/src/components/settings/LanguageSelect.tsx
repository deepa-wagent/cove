import { Globe } from "lucide-react";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { ApplicationCopy } from "@/messages";
import type { LocalePreference } from "@cove/api-contract";

export function LanguageSelect({ value, copy, disabled, onChange }: {
  value: LocalePreference;
  copy: ApplicationCopy;
  disabled: boolean;
  onChange: (language: LocalePreference) => void;
}) {
  const names = {
    system: copy.followSystem,
    en: copy.english,
    zh: "\u7b80\u4f53\u4e2d\u6587",
    ja: "\u65e5\u672c\u8a9e",
  } satisfies Record<LocalePreference, string>;
  return (
    <Select value={value} disabled={disabled} onValueChange={onChange}>
      <SelectTrigger data-setting="language" aria-label={copy.language} title={copy.settingsLanguageDetail}
        className="h-9 min-w-40 gap-2 text-xs">
        <Globe aria-hidden="true" size={14} className="text-muted-foreground" />
        <SelectValue>
          <span lang={value === "system" ? undefined : value}>{names[value]}</span>
        </SelectValue>
      </SelectTrigger>
      <SelectContent align="end">
        {Object.entries(names).map(([locale, name]) => (
          <SelectItem key={locale} value={locale}>
            <span lang={locale === "system" ? undefined : locale}>{name}</span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
