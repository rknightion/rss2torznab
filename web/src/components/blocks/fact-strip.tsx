import type * as React from "react";

import { cn } from "@/lib/utils";

export interface Fact {
  label: string;
  value: string;
  note?: string;
}

export interface FactStripProps extends React.ComponentProps<"dl"> {
  facts: Fact[];
  onCopyError?: (error: unknown, fact: Fact) => void;
}

/** Hairline-divided detail metadata. Values remain source-ordered and copyable. */
function FactStrip({ facts, onCopyError, className, ...props }: FactStripProps) {
  const copy = async (fact: Fact) => {
    try {
      if (!navigator.clipboard) {
        throw new Error("clipboard API is unavailable");
      }
      await navigator.clipboard.writeText(fact.value);
    } catch (error) {
      onCopyError?.(error, fact);
    }
  };

  return (
    <dl
      data-slot="fact-strip"
      className={cn(
        "grid grid-cols-[repeat(auto-fit,minmax(min(100%,11rem),1fr))] gap-px overflow-hidden rounded-lg bg-border",
        className,
      )}
      {...props}
    >
      {facts.map((fact) => (
        <div key={fact.label} className="min-w-0 bg-hover px-4 py-3">
          <dt className="text-sm font-medium text-ink-muted">{fact.label}</dt>
          <dd className="min-w-0">
            <button
              type="button"
              title={`Copy ${fact.label}`}
              aria-label={`Copy ${fact.label}: ${fact.value}`}
              onClick={() => void copy(fact)}
              className="block w-full text-left text-lg font-semibold wrap-anywhere text-ink outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
            >
              {fact.value}
            </button>
            {fact.note ? (
              <p className="mt-1 text-sm wrap-anywhere text-ink-muted">{fact.note}</p>
            ) : null}
          </dd>
        </div>
      ))}
    </dl>
  );
}

export { FactStrip };
