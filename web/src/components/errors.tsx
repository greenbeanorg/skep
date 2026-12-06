import type { ApiError } from "@/api/client";
import { Notice } from "@/components/ui/notice";

/** What to tell the user about an error (ADR 0008, decision 5). */
export function describeError(error: ApiError): { title: string; text: string } {
  if (error.isNetwork) {
    return { title: "skep-api cannot be reached", text: "Check that the service is running on the host." };
  }
  if (error.isAgentUnavailable) {
    return { title: "The host agent is not reachable", text: "skep-api answers, but skep-agent does not." };
  }
  if (error.code === "no_quorum") {
    const quorum = describeNoQuorum(error);
    if (quorum) return quorum;
  }
  if (error.code === "cluster_refused") {
    return { title: "The cluster refused", text: `${error.message}. Nothing was written.` };
  }
  switch (error.status) {
    case 403:
      return error.code === "forbidden" && error.details?.permission !== undefined
        ? { title: "Your role does not allow this", text: `It needs the permission ${String(error.details.permission)}.` }
        : { title: "The request was refused", text: error.message };
    case 404:
      return { title: "Not found", text: error.message };
    case 429:
      return { title: "Too many attempts", text: `Wait ${error.retryAfter ?? "a few"} seconds and try again.` };
    case 500:
      return { title: "Something went wrong on the server", text: "Give the request ID below to the administrator." };
  }
  if (error.status >= 500) {
    return { title: "The service is not available", text: error.message };
  }
  return { title: "The request failed", text: error.message };
}

/**
 * The refusals of a node without quorum and of a degraded session (web run
 * W1, D5, D8), in plain words. Buttons stay enabled; the refusal is shown
 * here, wherever an error is shown.
 */
function describeNoQuorum(error: ApiError): { title: string; text: string } | undefined {
  const reason = error.details?.reason;
  const outcome = error.details?.outcome;
  // The outcome comes first: whatever the reason, an unknown outcome is
  // never shown as "nothing was written".
  if (outcome === "unknown") {
    return {
      title: "The outcome is unknown",
      text: `${error.message}. It was not repeated: look at the current state before you try again.`,
    };
  }
  if (reason === "degraded_session") {
    return {
      title: "Refused: this session was opened without quorum",
      text:
        "A session opened while the cluster had no quorum may only read, run power actions and cancel tasks. " +
        "Nothing was written. Log in again once the cluster has quorum.",
    };
  }
  if (reason === "no_quorum") {
    return {
      title: "Refused: this node has no quorum",
      text:
        "Without quorum only reading, power actions and task cancellation are served. Nothing was written. " +
        "Try again once the cluster has quorum.",
    };
  }
  if (outcome === "not_written") {
    return { title: "Nothing was written", text: error.message };
  }
  return undefined;
}

/** Shows an API error. With `stale`, it sits above data that is still shown. */
export function ErrorNotice({
  error,
  onRetry,
  stale,
  className,
}: {
  error: ApiError;
  onRetry?: () => void;
  stale?: boolean;
  className?: string;
}) {
  const { title, text } = describeError(error);
  return (
    <Notice tone="bad" title={title} className={className ?? "mb-4"}>
      <p>
        {text}
        {stale ? " Showing the last data received." : ""}
      </p>
      <div className="mt-1 flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
        <span className="font-mono">{error.code}</span>
        {error.requestId ? <span className="font-mono">request {error.requestId}</span> : null}
        {onRetry ? (
          <button type="button" className="underline underline-offset-2" onClick={onRetry}>
            Try again
          </button>
        ) : null}
      </div>
    </Notice>
  );
}

/** A short inline form error with the request ID. */
export function InlineError({ error }: { error: ApiError }) {
  const { title, text } = describeError(error);
  return (
    <Notice tone="bad" title={title}>
      <p>{text}</p>
      {error.requestId ? <p className="mt-1 font-mono text-xs text-muted-foreground">request {error.requestId}</p> : null}
    </Notice>
  );
}
