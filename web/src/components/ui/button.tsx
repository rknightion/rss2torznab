import { Button as ButtonPrimitive } from "@base-ui/react/button";
import { cva, type VariantProps } from "class-variance-authority";

import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "group/button inline-flex shrink-0 items-center justify-center rounded-md border border-transparent bg-clip-padding text-base font-semibold transition-shadow outline-hidden select-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring aria-busy:pointer-events-none disabled:not-aria-busy:pointer-events-none disabled:not-aria-busy:border-border disabled:not-aria-busy:bg-hover disabled:not-aria-busy:text-ink-faint disabled:not-aria-busy:shadow-none data-disabled:not-aria-busy:pointer-events-none data-disabled:not-aria-busy:border-border data-disabled:not-aria-busy:bg-hover data-disabled:not-aria-busy:text-ink-faint data-disabled:not-aria-busy:shadow-none aria-invalid:border-destructive [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default:
          "border-action-edge bg-action font-bold text-on-action shadow-[inset_0_1px_0_color-mix(in_srgb,var(--color-fg-on-nav)_45%,transparent),inset_0_-2px_0_color-mix(in_srgb,currentColor_16%,transparent),0_1px_2px_color-mix(in_srgb,currentColor_12%,transparent)] hover:underline hover:underline-offset-4 active:shadow-none",
        outline:
          "border-strong bg-background text-foreground hover:bg-hover aria-expanded:bg-selected",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-selected aria-expanded:bg-selected",
        ghost: "text-foreground hover:bg-hover aria-expanded:bg-selected",
        destructive:
          "border-action-destructive-edge bg-action-destructive text-on-action-destructive hover:underline hover:underline-offset-4",
        link: "text-primary underline-offset-4 hover:underline",
      },
      size: {
        default: "min-h-9 gap-2 px-3",
        xs: "min-h-6 gap-1 px-2 text-xs [&_svg:not([class*='size-'])]:size-3",
        sm: "min-h-7 gap-1 px-2 text-sm [&_svg:not([class*='size-'])]:size-3.5",
        lg: "min-h-11 gap-2 px-4 text-lg",
        icon: "size-9",
        "icon-xs": "size-6 [&_svg:not([class*='size-'])]:size-3",
        "icon-sm": "size-7",
        "icon-lg": "size-11",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

type ButtonProps = ButtonPrimitive.Props &
  VariantProps<typeof buttonVariants> & {
    /**
     * A write the operator just started is in flight. The button keeps its
     * full fill, gains the decorative spinner, sets `aria-busy` and stops
     * accepting presses while staying focusable, so keyboard focus is not
     * dropped to the page. The caller supplies the present-participle label
     * ("Saving", "Retiring").
     */
    busy?: boolean;
  };

function Button({
  className,
  variant = "default",
  size = "default",
  busy = false,
  disabled,
  focusableWhenDisabled,
  children,
  ...props
}: ButtonProps) {
  return (
    <ButtonPrimitive
      data-slot="button"
      aria-busy={busy || undefined}
      disabled={busy || disabled}
      focusableWhenDisabled={focusableWhenDisabled ?? (busy || undefined)}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    >
      {busy && (
        <span
          aria-hidden="true"
          data-slot="button-spinner"
          className="size-[11px] shrink-0 animate-spin rounded-full border-[1.5px] border-current/40 border-t-current motion-reduce:animate-none"
        />
      )}
      {children}
    </ButtonPrimitive>
  );
}

export type { ButtonProps };
export { Button, buttonVariants };
