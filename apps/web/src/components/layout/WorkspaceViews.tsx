import { useApplicationCopy } from "@/messages/use-application-copy";
import { MessageCircle, MessagesSquare, SquarePen } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { useWorkspaceViews } from "@/hooks/workspace/use-workspace-views";
import { workspaceStyles } from "@/styles/workspace";

const views = [
  { id: "chat", icon: MessageCircle },
  { id: "workbench", icon: SquarePen },
  { id: "debate", icon: MessagesSquare },
] as const;

export function WorkspaceViews({ views: state }: { views: ReturnType<typeof useWorkspaceViews> }) {
  const copy = useApplicationCopy();
  return (
    <div role="group" aria-label={copy.workspaceView} className={workspaceStyles.viewSwitcher}>
      {views.map(({ id, icon: Icon }) => {
        const label = copy[id];
        const current = state.view === id;
        const title = id === "debate" && !current
          ? state.resumeTitle ? `Return to debate: ${state.resumeTitle}` : copy.newDebate
          : label;
        return (
          <Button
            key={id}
            type="button"
            size="sm"
            variant="ghost"
            aria-pressed={current}
            title={title}
            className={workspaceStyles.viewButton}
            disabled={state.disabled || (id === "debate" && state.disableDebate) ||
              (id === "workbench" && state.disableWorkbench)}
            onClick={() => state.select(id)}
          >
            <Icon aria-hidden="true" />
            {label}
          </Button>
        );
      })}
    </div>
  );
}
