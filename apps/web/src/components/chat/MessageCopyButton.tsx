import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/tooltip";
import { copyText } from "@/lib/clipboard";
import { useApplicationCopy } from "@/messages/use-application-copy";

export function MessageCopyButton({ text, kind, className }: {
  text: string;
  kind: "message" | "answer" | "selection";
  className?: string;
}) {
  const copy = useApplicationCopy();
  const label = kind === "message" ? copy.copyMessage
    : kind === "answer" ? copy.copyAnswer : copy.copySelection;
  const [status, setStatus] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    setStatus("idle");
  }, [text]);
  useEffect(() => {
    if (status === "idle") return;
    const timer = window.setTimeout(() => setStatus("idle"), 2000);
    return () => window.clearTimeout(timer);
  }, [status]);

  if (!text.trim()) return null;
  return (
    <>
      <Tooltip content={status === "copied" ? copy.copied : label}>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className={className}
          aria-label={label}
          onClick={async () => setStatus((await copyText(text)) ? "copied" : "failed")}
        >
          {status === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
        </Button>
      </Tooltip>
      {status === "failed" && <span role="alert" className="text-xs text-destructive">{copy.copyFailed}</span>}
      {status === "copied" && <span role="status" className="sr-only">{copy.copied}</span>}
    </>
  );
}
