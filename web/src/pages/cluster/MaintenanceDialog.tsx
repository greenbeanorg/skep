import type { ClusterMember } from "@/api/types";
import { ConfirmDialog } from "@/pages/users/dialogs";

/**
 * The confirmation before maintenance is set or cleared (web run W1, D4): it
 * names the node and says what maintenance does.
 */
export function MaintenanceDialog({
  member,
  on,
  busy,
  onConfirm,
  onClose,
}: {
  member: ClusterMember;
  on: boolean;
  busy: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <ConfirmDialog
      title={on ? `Put ${member.name} into maintenance?` : `Take ${member.name} out of maintenance?`}
      confirmLabel={on ? "Put into maintenance" : "Take out of maintenance"}
      onConfirm={onConfirm}
      onClose={onClose}
      busy={busy}
    >
      {on ? (
        <div className="space-y-2 text-sm">
          <p>
            While <span className="font-medium">{member.name}</span> is in maintenance, its agent refuses every new task
            except guest stops. Tasks that are already running go on, and its guests keep running.
          </p>
          <p className="text-muted-foreground">The change is written to the cluster; it needs quorum.</p>
        </div>
      ) : (
        <div className="space-y-2 text-sm">
          <p>
            <span className="font-medium">{member.name}</span> accepts new tasks again once maintenance is off.
          </p>
          <p className="text-muted-foreground">The change is written to the cluster; it needs quorum.</p>
        </div>
      )}
    </ConfirmDialog>
  );
}
