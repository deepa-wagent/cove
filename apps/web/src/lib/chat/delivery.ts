import { englishConversationCopy } from "@/messages";
import {
  allowsNoAuthentication,
  connectionLabel,
  type Connection,
} from "@/lib/provider-presets";
import type { ActiveModelSet } from "@/components/providers/model-selection";

export function deliverySummary(
  targets: ActiveModelSet,
  profiles: Connection[],
  copy = englishConversationCopy,
) {
  const recipients = targets.map((target) => {
    const profile = profiles.find((item) => item.id === target.providerId);
    const local = profile?.kind === "local";
    const server =
      profile?.kind === "openai_compatible" &&
      allowsNoAuthentication(profile.endpoint);
    const name = local ? copy.onThisMac : profile
      ? connectionLabel(profile, profiles)
      : "Unavailable provider";
    const location = server ? name + " (" + copy.localServer.toLowerCase() + ")" : name;
    return {
      name,
      modelId: target.modelId,
      location,
      local,
      server,
      label: location + " · " + target.modelId,
      detail:
        location +
        " / " +
        target.modelId +
        (local ? "" : " · " + (profile?.endpoint ?? "Unavailable")),
    };
  });
  const destinations = [...new Set(recipients.map((item) => item.location))];
  const summary =
    destinations.length === 1
      ? destinations[0] +
        " · " +
        targets.map((target) => target.modelId).join(", ")
      : recipients.map((item) => item.label).join(" + ");
  // Lead with the boundary when truncating a mixed selection in a narrow window.
  const locations = [
    recipients.some((item) => !item.local && !item.server) && copy.external,
    recipients.some((item) => item.server) && copy.localServer,
    recipients.some((item) => item.local) && copy.onThisMac,
  ].filter(Boolean);
  const mixed = locations.length > 1 ? locations.join(" + ") : undefined;
  return {
    recipients,
    destinations,
    summary,
    mixed,
    allLocal: recipients.length > 0 && recipients.every((item) => item.local),
  };
}
