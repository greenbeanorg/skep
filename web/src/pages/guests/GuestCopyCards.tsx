// The cards of a guest's page about its other copies (ADR 0014, step 9a-4,
// D8 to D12, and amendment 11): Move, Replication and Backups, one set of
// components for a VM and a jail alike. Move and Replication share one read
// of the replication. Restore is not here:
// it is on the page "Backups and replicas" only.

import { useState } from "react";

import { api } from "@/api/client";
import { useQuery } from "@/api/hooks";
import type { ReplicationView } from "@/api/types";

import { BackupsCard } from "./BackupsCard";
import { CARD_ACTIVE_MS, CARD_REFRESH_MS } from "./common";
import { useAfterMove, useOwnerKey } from "./move";
import { MoveCard, type MovableGuest } from "./MoveCard";
import { ReplicationCard } from "./ReplicationCard";

export function GuestCopyCards({ guest }: { guest: MovableGuest }) {
  const { kind, id, name } = guest;
  // Every 10 s in the background; every 2 s while a copy runs (D6).
  const [active, setActive] = useState(false);
  const replication = useQuery<ReplicationView>(useOwnerKey(`replication:${kind}:${id}`), (o) => api.replication(kind, id, o), {
    refreshMs: active ? CARD_ACTIVE_MS : CARD_REFRESH_MS,
  });
  useAfterMove(replication.refresh);
  return (
    <>
      <MoveCard guest={guest} replication={replication} />
      <ReplicationCard kind={kind} id={id} name={name} live={replication} onActive={setActive} />
      <BackupsCard kind={kind} id={id} name={name} />
    </>
  );
}
