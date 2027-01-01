import { useId, useState } from "react";
import type { AttachmentSnapshot, LocalSearchHit } from "@cove/api-contract";
import { highlight } from "@/components/search/search-sources";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";

const singleHan = /^\p{Script=Han}\p{Mark}*$/u;
const singleGlyph = /^(?:\p{Script=Han}|\p{Punctuation})\p{Mark}*$/u;

function resultExcerpt(text: string, mediaType: AttachmentSnapshot["media_type"]) {
  if (mediaType !== "application/pdf") return text;

  const lines = text.split("\n");
  const excerpt: string[] = [];
  // Repair long runs of single Chinese glyphs in the card preview.
  for (let start = 0; start < lines.length;) {
    let end = start;
    let hanCount = 0;
    while (end < lines.length && singleGlyph.test(lines[end].trim())) {
      if (singleHan.test(lines[end].trim())) hanCount++;
      end++;
    }
    if (hanCount >= 5) excerpt.push(lines.slice(start, end).map(line => line.trim()).join(""));
    else excerpt.push(...lines.slice(start, Math.max(start + 1, end)));
    start = Math.max(start + 1, end);
  }
  return excerpt.join("\n");
}

export function DocumentSearchResult({ hit, literal, embedded, hybrid, checked, disabled, select, preview }: {
  hit: LocalSearchHit;
  literal?: RegExp;
  embedded: boolean;
  hybrid: boolean;
  checked: boolean;
  disabled: boolean;
  select: () => void;
  preview: () => void;
}) {
  const sectionIds = hit.source.sections.map(section => section.id).join(", ");
  const [expanded, setExpanded] = useState(false);
  const passageId = useId();
  const longPassage = hit.text.length > 120 || hit.text.includes("\n");
  const text = expanded ? hit.text : resultExcerpt(hit.text, hit.source.media_type);

  return (
    <article data-selected={checked} className={embedded
      ? "min-w-0 space-y-1 border-t border-border px-2 py-2 data-[selected=true]:bg-accent/60"
      : "min-w-0 space-y-2 rounded-xl border border-border p-3"}>
      <label className="flex min-w-0 cursor-pointer items-start gap-2">
        <Checkbox className="mt-0.5 shrink-0" disabled={disabled} checked={checked} onCheckedChange={select} />
        <span className={embedded ? "flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2" : "min-w-0 flex-1"}>
          <strong className="block truncate text-sm font-medium" title={hit.source.name}>{hit.source.name}</strong>
          <span className="block truncate text-xs text-muted-foreground" title={sectionIds}>{sectionIds}</span>
          {hybrid && hit.matched_by?.length ? (
            <span className="text-xs text-muted-foreground">
              {hit.matched_by.includes("exact") ? "Exact match" : hit.matched_by.includes("keyword") ? "Keyword match" : "Semantic match"}
            </span>
          ) : null}
        </span>
        <span className="shrink-0 text-xs tabular-nums text-muted-foreground" title="Similarity">
          <span className={embedded ? "" : "sr-only"}>Similarity </span>{hit.score.toFixed(3)}
        </span>
      </label>
      <p id={passageId} className={embedded
        ? "ml-6 whitespace-pre-wrap text-[13px] leading-5 [overflow-wrap:anywhere]" + (longPassage && !expanded ? " line-clamp-2" : "")
        : "line-clamp-3 whitespace-pre-wrap text-sm leading-relaxed [overflow-wrap:anywhere]"}>
        {highlight(text, literal)}
      </p>
      <div className={embedded ? "ml-6 flex flex-wrap gap-x-4 gap-y-1" : undefined}>
        {embedded && longPassage && (
          <Button type="button" variant="link" size="none" className="text-xs" aria-controls={passageId}
            aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {expanded ? "Collapse passage" : "Show full passage"}
          </Button>
        )}
        <Button type="button" variant="link" size="none" className="text-xs" onClick={preview}>
          View cited source sections
        </Button>
      </div>
    </article>
  );
}
