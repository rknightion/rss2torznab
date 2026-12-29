"use client";

import * as React from "react";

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
  const [status, setStatus] = React.useState("");
  const frame = React.useRef<number | null>(null);

  React.useEffect(
    () => () => {
      if (frame.current !== null) cancelAnimationFrame(frame.current);
    },
    [],
  );

  const announce = (message: string) => {
    if (frame.current !== null) {
      cancelAnimationFrame(frame.current);
      frame.current = null;
    }
    setStatus((prev) => {
      if (prev === message) {
        frame.current = requestAnimationFrame(() => {
          frame.current = null;
          setStatus(message);
        });
        return "";
      }
      return message;
    });
  };

  const copy = async (fact: Fact) => {
    try {
      if (!navigator.clipboard) {
        throw new Error("clipboard API is unavailable");
      }
      await navigator.clipboard.writeText(fact.value);
      announce(`Copied ${fact.label}.`);
    } catch (error) {
      announce(`Could not copy ${fact.label}.`);
      onCopyError?.(error, fact);
    }
  };

  return (
    <>
      <dl
        data-slot="fact-strip"
        className={cn("flex flex-wrap gap-px overflow-hidden rounded-lg bg-border", className)}
        {...props}
      >
        {facts.map((fact) => (
          <div key={fact.label} className="min-w-0 flex-[1_1_11rem] bg-hover px-4 py-3">
            <dt className="text-sm font-medium text-ink-muted">{fact.label}</dt>
            <dd className="min-w-0">
              <button
                type="button"
                title={`Copy ${fact.label}`}
                aria-label={`Copy ${fact.label}: ${fact.value}`}
                onClick={() => void copy(fact)}
                className="block w-full text-left text-lg font-semibold wrap-anywhere text-ink hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring"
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
      <span role="status" aria-atomic="true" className="sr-only">
        {status}
      </span>
    </>
  );
}

export { FactStrip };
