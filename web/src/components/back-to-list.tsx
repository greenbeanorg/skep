import { NodeLink } from "@/app/node";
import { useNodeScope } from "@/app/nodescope";
import { ChevronLeftIcon } from "@/components/icons";

/** The link back to the list, on the owning node. */
export function BackToList({ to, label }: { to: string; label: string }) {
  const { label: node } = useNodeScope();
  return (
    <NodeLink
      to={to}
      className="mb-3 inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
      data-testid="back-to-list"
    >
      <ChevronLeftIcon className="size-3.5" />
      {node ? `${label} on ${node}` : label}
    </NodeLink>
  );
}
