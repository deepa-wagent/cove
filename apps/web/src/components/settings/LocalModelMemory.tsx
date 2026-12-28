import { MemoryStick } from "lucide-react";

export function LocalModelMemory({ gb }: { gb?: number }) {
  if (gb == null) return null;
  return (
    <p className="model-memory mt-2 flex items-center gap-1.5 text-xs font-medium" data-gb={gb}>
      <MemoryStick aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
      Suggested Mac memory · {gb} GB+
    </p>
  );
}
