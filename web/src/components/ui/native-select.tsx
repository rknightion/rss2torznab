import * as React from "react"
import { CaretDownIcon } from "@phosphor-icons/react"

import { cn } from "@/lib/utils"

// A styled native <select>. Use it where the browser's own control is the
// right one: form fields and filter rows that need native keyboard, form
// submission and type-ahead semantics. `Select` is the custom listbox for
// pickers that need rich items. It is a one-row picker: `size` here is the
// control height, and the native multi-row `size` and `multiple` attributes
// are not supported.
//
// `className` styles the wrapper, so width and layout classes size the whole
// control and the caret stays inside it. `selectClassName` reaches the inner
// <select> (font, colour). The wrapper is a span so the control stays valid
// inside a <label>.
type NativeSelectProps = Omit<React.ComponentProps<"select">, "size" | "multiple"> & {
  size?: "sm" | "default"
  selectClassName?: string
}

function NativeSelect({
  className,
  selectClassName,
  size = "default",
  ...props
}: NativeSelectProps) {
  return (
    <span
      data-slot="native-select-wrapper"
      className={cn(
        "group/native-select relative block w-full min-w-0 has-[select:disabled]:opacity-50",
        className
      )}
    >
      <select
        data-slot="native-select"
        data-size={size}
        className={cn(
          "w-full min-w-0 appearance-none rounded-md border border-input bg-transparent py-1 pr-8 pl-2.5 text-sm text-foreground transition-colors outline-none scheme-light focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 data-[size=default]:h-8 data-[size=sm]:h-7 dark:bg-input/30 dark:scheme-dark dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40",
          selectClassName
        )}
        {...props}
      />
      <CaretDownIcon
        aria-hidden="true"
        data-slot="native-select-icon"
        className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted-foreground select-none"
      />
    </span>
  )
}

function NativeSelectOption({ className, ...props }: React.ComponentProps<"option">) {
  return (
    <option
      data-slot="native-select-option"
      className={cn("bg-popover text-popover-foreground", className)}
      {...props}
    />
  )
}

function NativeSelectOptGroup({ className, ...props }: React.ComponentProps<"optgroup">) {
  return (
    <optgroup
      data-slot="native-select-optgroup"
      className={cn("bg-popover text-popover-foreground", className)}
      {...props}
    />
  )
}

export { NativeSelect, NativeSelectOption, NativeSelectOptGroup }
export type { NativeSelectProps }
