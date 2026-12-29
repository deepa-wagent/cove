import { ChartNoAxesColumn } from "lucide-react";
import type { CloudSpeechProfile, CloudSpeechProvider, SpeechConfiguration, SpeechSettings } from "@cove/api-contract";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure, DisclosureContent, DisclosureTrigger } from "@/components/ui/disclosure";
import { FrontSelect } from "@/components/ui/front-select";

export function SpeechPlaybackSettings({settings, destination, cloud, keyBusy, update}: {
  settings: SpeechSettings;
  destination?: CloudSpeechProvider;
  cloud?: CloudSpeechProfile;
  keyBusy: boolean;
  update: (patch: Partial<SpeechSettings>) => void;
}) {
  const mode = settings.auto_read ?? "off";
  const approvals = (approved: boolean) => destination && cloud ? {
    cloud_profiles: {...settings.cloud_profiles, [destination.id]: {...cloud, auto_read_approved: approved || undefined}},
  } : {};
  return <div className="grid min-w-0 gap-4">
    <FrontSelect label="Read new answers automatically" value={mode} disabled={keyBusy || !!destination && !destination.configured}
      onValueChange={value => {
        if (mode !== value) update({auto_read: value as SpeechSettings["auto_read"], ...approvals(false)});
      }}
      options={[
        {value: "off", label: "Off"},
        {value: "completed", label: "After each answer finishes"},
        {value: "streaming", label: "While the answer streams"},
      ]} />
    {mode !== "off" && destination && cloud && <label className="flex items-start gap-2 rounded-xl border border-border p-3 text-sm">
      <Checkbox className="mt-0.5 shrink-0" aria-label={`Allow automatic reading with ${destination.name}`}
        disabled={keyBusy || !destination.configured} checked={!!cloud.auto_read_approved} onCheckedChange={value => update(approvals(value === true))} />
      <span>Allow automatic reading with {destination.name}
        <span className="mt-1 block text-xs leading-relaxed text-muted-foreground">
          Cove will send {mode === "streaming" ? "parts of new answers as they arrive" : "new completed answers"} to {destination.name} without asking each time.
          {" "}Local-only answers stay on this Mac. Charges may apply.
        </span>
      </span>
    </label>}
    <label className="flex items-start gap-2 text-sm">
      <Checkbox className="mt-0.5 shrink-0" aria-label="Continue reading across chats" checked={!!settings.continue_across_chats}
        onCheckedChange={value => update({continue_across_chats: value === true || undefined})} />
      <span>Continue reading across chats
        <span className="mt-1 block text-xs text-muted-foreground">Keep the current answer playing when you switch chats.</span>
      </span>
    </label>
  </div>;
}

export function SpeechUsageDetails({usage, providers}: Pick<SpeechConfiguration, "usage" | "providers">) {
  if (!usage) return null;
  const rows = [{id: "local", name: "On this Mac"}, ...providers ?? []];
  return <Disclosure className="min-w-0 rounded-xl border border-border p-3">
    <DisclosureTrigger className="text-sm font-medium">
      <ChartNoAxesColumn aria-hidden="true" className="size-4 text-muted-foreground" />Speech usage
    </DisclosureTrigger>
    <DisclosureContent>
      <p className="my-3 text-xs leading-relaxed text-muted-foreground">
        Totals since the Local Service started. Providers calculate charges separately.
      </p>
      <div className="overflow-x-auto">
        <table aria-label="Speech usage by provider" className="w-full text-right text-xs tabular-nums">
          <thead className="text-muted-foreground"><tr>
            <th scope="col" className="text-left font-medium">Provider</th>
            {["Characters", "Requests", "Cache hits"].map(title => <th key={title} scope="col" className="py-1 pl-3 font-medium">{title}</th>)}
          </tr></thead>
          <tbody>{rows.map(({id, name}) => <tr key={id} className="border-t border-border">
            <th scope="row" className="py-2 text-left font-medium">{name}</th>
            <td className="pl-3">{(usage[id]?.characters ?? 0).toLocaleString()}</td>
            <td className="pl-3">{(usage[id]?.requests ?? 0).toLocaleString()}</td>
            <td className="pl-3">{(usage[id]?.cache_hits ?? 0).toLocaleString()}</td>
          </tr>)}</tbody>
        </table>
      </div>
    </DisclosureContent>
  </Disclosure>;
}
