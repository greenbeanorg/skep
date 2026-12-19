// The two cards a guest's page gets in step 9a-4 (ADR 0014, D8 to D12),
// one set of components for a VM and a jail alike. Restore is not here:
// it is on the page "Backups and replicas" only.

import type { GuestKind } from "@/api/types";

import { BackupsCard } from "./BackupsCard";
import { ReplicationCard } from "./ReplicationCard";

export function GuestCopyCards({ kind, id, name }: { kind: GuestKind; id: string; name: string }) {
  return (
    <>
      <ReplicationCard kind={kind} id={id} name={name} />
      <BackupsCard kind={kind} id={id} name={name} />
    </>
  );
}
