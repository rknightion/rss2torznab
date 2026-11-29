import * as React from "react"

import { cn } from "@/lib/utils"

export interface Fact {
  label: string
  value: string
  note?: string
}

export interface FactStripProps extends React.ComponentProps<"dl"> {
  facts: Fact[]
  onCopyError?: (error: unknown, fact: Fact) => void
}

/** Hairline-divided detail metadata. Values remain source-ordered and copyable. */
function FactStrip({ facts, onCopyError, className, ...props }: FactStripProps) {
  const copy = async (fact: Fact) => {
    try {
      if (!navigator.clipboard) {
        throw new Error("clipboard API is unavailable")
      }
      await navigator.clipboard.writeText(fact.value)
    } catch (error) {
      onCopyError?.(error, fact)
    }
  }

  return (
    <dl
      data-slot="fact-strip"
      className={cn("grid grid-cols-2 gap-px border-y border-border bg-border sm:grid-cols-3 lg:grid-cols-6", className)}
      {...props}
    >
      {facts.map((fact) => (
        <div key={fact.label} className="min-w-0 bg-surface px-4 py-2">
          <dt className="font-mono text-2xs font-medium tracking-label text-ink-muted uppercase">{fact.label}</dt>
          <dd className="min-w-0">
            <button
              type="button"
              title={`Copy ${fact.label}`}
              aria-label={`Copy ${fact.label}: ${fact.value}`}
              onClick={() => void copy(fact)}
              className="block w-full truncate text-left font-mono text-sm font-medium text-ink outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
            >
              {fact.value}
            </button>
            {fact.note ? <p className="mt-0.5 truncate text-xs text-ink-muted">{fact.note}</p> : null}
          </dd>
        </div>
      ))}
    </dl>
  )
}

export { FactStrip }
