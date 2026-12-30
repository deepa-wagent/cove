import { Clock3 } from "lucide-react";
import { useId, useLayoutEffect, useState } from "react";
import { observeBrowserSessionExpiry } from "@/api/client";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogOverlay,
  DialogTitle,
} from "@/components/ui/dialog";
import { useWorkspaceActive } from "@/lib/workspace-active";
import { dialogStyles } from "@/styles/conversation-dialog";

export function BrowserSessionNotice() {
  const active = useWorkspaceActive();
  const descriptionId = useId();
  const [status, setStatus] = useState<"active" | "expired" | "dismissed">(
    "active",
  );

  // Subscribe before Chat starts its queries. Background retries in this tab
  // must not interrupt someone copying their work after dismissing the notice.
  useLayoutEffect(() => {
    if (!active || status !== "active") return;
    return observeBrowserSessionExpiry(() => setStatus("expired"));
  }, [active, status]);

  const dismiss = () => setStatus("dismissed");
  return (
    <Dialog
      open={status === "expired"}
      onClose={dismiss}
      layer="confirmation"
      className={dialogStyles.conversationDialog}
    >
      <DialogOverlay className={dialogStyles.conversationDialog_backdrop} />
      <div className={dialogStyles.conversationDialog_viewport}>
        <DialogContent
          aria-describedby={descriptionId}
          className={dialogStyles.conversationDialog_panel}
        >
          <div className={dialogStyles.confirmationDialog_icon} aria-hidden="true">
            <Clock3 size={20} />
          </div>
          <DialogTitle as="h2">Reopen Cove to continue</DialogTitle>
          <p id={descriptionId}>
            This tab’s session has expired. Click the Cove icon in the Mac menu
            bar and choose <strong>Open Chat</strong> to continue in a new tab.
            Copy any unsaved work before closing this tab.
          </p>
          <div className={dialogStyles.conversationDialog_actions}>
            <Button type="button" onClick={dismiss}>
              Got it
            </Button>
          </div>
        </DialogContent>
      </div>
    </Dialog>
  );
}
