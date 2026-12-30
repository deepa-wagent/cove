import { useQuery } from "@tanstack/react-query";
import { getDebate } from "@/api/debates";
import { debateKeys } from "@/api/queryKeys";

// Chat only needs the cached topic. Keep the debate worker in the lazy workspace.
export function useDebateTopic(id?: string) {
  return useQuery({
    queryKey: debateKeys.detail(id ?? ""),
    queryFn: () => getDebate(id ?? ""),
    enabled: false,
    select: (view) => view.session.topic,
  }).data;
}
