import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure, DisclosureContent, DisclosureTrigger } from "@/components/ui/disclosure";
import { RadioCard, RadioGroup } from "@/components/ui/radio-group";
import {
  chatChoices,
  defaultChatAppearance,
  setChatAppearance,
  useChatAppearance,
} from "@/theme/chat-appearance";
import { cn } from "@/lib/utils";

const fields = [
  ["font", "Answer font"],
  ["size", "Answer size"],
  ["width", "Reading width"],
  ["bubble", "My messages"],
  ["background", "Background"],
] as const;

const enhancements = [
  ["motion", "Chat motion", "Animate the harbor, attachments and composer when motion is allowed."],
  ["visualReplies", "Visual replies", "Request interactive layouts from supported models and enhance compatible Markdown replies."],
] as const;

export function ChatAppearanceSettings() {
  const appearance = useChatAppearance();
  const summary = fields.map(([field]) => appearance[field]).join(" · ");

  return (
    <Disclosure className="@container border-b">
      <DisclosureTrigger type="button" data-setting="chat-appearance" aria-label="Chat appearance"
        className="min-h-12 gap-2 py-3 text-[13px] font-semibold">
        Chat appearance
        <span className="ml-auto hidden truncate text-xs font-normal text-muted-foreground capitalize @min-[470px]:inline">
          {summary}
        </span>
      </DisclosureTrigger>
      <DisclosureContent className="pb-4">
        <div aria-label="Chat preview" role="group"
          className="rounded-xl border bg-card p-3 [background-image:var(--chat-pattern,none)] [background-size:var(--chat-pattern-size,auto)]">
          <div className={cn("mx-auto grid gap-1.5 text-[13px] leading-5",
            appearance.width === "narrow" && "@min-[450px]:max-w-[66%]",
            appearance.width === "standard" && "@min-[450px]:max-w-[83%]")}>
            <p className="justify-self-end rounded-xl rounded-br-sm bg-(--chat-bubble) px-3 py-1.5">
              Give me an opening line.
            </p>
            <p className="[font-family:var(--chat-font)] [font-size:var(--chat-answer-size)] leading-[1.65]">At dawn, the bay was still as glass.</p>
          </div>
        </div>
        <div className="my-4 grid gap-3 @min-[530px]:grid-cols-2 @min-[530px]:gap-x-5">
          {fields.map(([field, label]) => (
            <div key={field}>
              <p className="mb-1.5 text-xs font-medium">{label}</p>
              <RadioGroup aria-label={label} value={appearance[field]}
                className="grid-cols-3 gap-1 rounded-xl border bg-muted/60 p-1"
                onValueChange={value => setChatAppearance({ [field]: value })}>
                {chatChoices[field].map(choice => (
                  <RadioCard
                    key={choice}
                    value={choice}
                    className={cn(
                      "min-h-8 min-w-0 border-transparent px-0 py-1 text-center text-xs text-muted-foreground hover:text-foreground pointer-coarse:min-h-11",
                      "data-[state=checked]:border-primary/25 data-[state=checked]:bg-popover data-[state=checked]:font-semibold data-[state=checked]:text-primary data-[state=checked]:shadow-xs",
                      choice === "serif" && "font-serif text-sm",
                      choice === "mono" && "font-mono",
                    )}
                  >
                    {choice[0].toUpperCase() + choice.slice(1)}
                  </RadioCard>
                ))}
              </RadioGroup>
            </div>
          ))}
        </div>
        {enhancements.map(([field, label, detail]) => (
          <AppearanceOption key={field} id={field} label={label} detail={detail}
            checked={appearance[field]} onChange={value => setChatAppearance({ [field]: value })} />
        ))}
        <div role="group" aria-labelledby="followUpSuggestions-label">
          <AppearanceOption id="followUpSuggestions" label="Follow-up suggestions"
            detail="Press Tab to insert a suggestion after a reply, or Esc to dismiss it."
            controls="modelPredictions" checked={appearance.followUpSuggestions}
            onChange={enabled => setChatAppearance(enabled
              ? { followUpSuggestions: true }
              : { followUpSuggestions: false, modelPredictions: false })} />
          <div className="relative pl-7">
            <span aria-hidden="true" className="absolute left-2 top-0 h-[18px] w-3 rounded-bl-md border-b border-l border-input" />
            <AppearanceOption id="modelPredictions" label="Predict with the chat model"
              detail="Use up to four recent exchanges in one extra request to the same model. Extra tokens may cost money. Leave off for local templates only."
              disabled={!appearance.followUpSuggestions} checked={appearance.modelPredictions}
              onChange={modelPredictions => setChatAppearance({ modelPredictions })} />
          </div>
        </div>
        <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t pt-2">
          <p className="text-xs text-muted-foreground">Changes apply immediately in this browser.</p>
          <Button variant="ghost" size="xs" type="button" className="text-xs text-primary"
            onClick={() => setChatAppearance(defaultChatAppearance)}>Reset chat appearance</Button>
        </div>
      </DisclosureContent>
    </Disclosure>
  );
}

function AppearanceOption({ id, label, detail, controls, disabled, checked, onChange }: {
  id: string;
  label: string;
  detail: string;
  controls?: string;
  disabled?: boolean;
  checked: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <div className="flex items-center justify-between gap-3 py-2">
      <label htmlFor={id} className={cn("flex-1 text-[13px] font-semibold leading-5",
        disabled ? "cursor-not-allowed text-muted-foreground/70" : "cursor-pointer")}>
        <span id={id + "-label"}>{label}</span>
        <span id={id + "-detail"} className={cn("block text-xs font-normal leading-5", !disabled && "text-muted-foreground")}>
          {detail}
        </span>
      </label>
      <Checkbox id={id} aria-labelledby={id + "-label"} aria-describedby={id + "-detail"}
        aria-controls={controls} className="size-5" disabled={disabled} checked={checked}
        onCheckedChange={value => onChange(value === true)} />
    </div>
  );
}
