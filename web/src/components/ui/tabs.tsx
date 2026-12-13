"use client";

import { Tabs as TabsPrimitive } from "@base-ui/react/tabs";
import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";

import { cn } from "@/lib/utils";

// Base UI's Tabs.Panel always registers its own generated id for the
// trigger's aria-controls, so a supplied panel id leaves aria-controls
// pointing at nothing. TabsContent records a supplied id here while its panel
// element is mounted, and TabsTrigger passes it as aria-controls.
type PanelIds = {
  ids: ReadonlyMap<unknown, string>;
  register: (value: unknown, id: string) => () => void;
};

const PanelIdsContext = React.createContext<PanelIds | null>(null);

function usePanelIds(): PanelIds {
  const [ids, setIds] = React.useState<ReadonlyMap<unknown, string>>(() => new Map());
  const register = React.useCallback((value: unknown, id: string) => {
    setIds((prev) => {
      if (prev.get(value) === id) return prev;
      const next = new Map(prev);
      next.set(value, id);
      return next;
    });
    return () =>
      setIds((prev) => {
        if (prev.get(value) !== id) return prev;
        const next = new Map(prev);
        next.delete(value);
        return next;
      });
  }, []);
  return React.useMemo(() => ({ ids, register }), [ids, register]);
}

function Tabs({ className, orientation = "horizontal", ...props }: TabsPrimitive.Root.Props) {
  const panelIds = usePanelIds();
  return (
    <PanelIdsContext.Provider value={panelIds}>
      <TabsPrimitive.Root
        data-slot="tabs"
        orientation={orientation}
        className={cn("group/tabs flex gap-2 data-[orientation=horizontal]:flex-col", className)}
        {...props}
      />
    </PanelIdsContext.Provider>
  );
}

const tabsListVariants = cva(
  "group/tabs-list relative isolate inline-flex w-fit max-w-full flex-wrap items-center justify-start text-ink-muted data-[orientation=vertical]:h-fit data-[orientation=vertical]:flex-col",
  {
    variants: {
      variant: {
        default: "min-h-9 rounded-lg bg-hover p-1",
        line: "gap-1 bg-transparent",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  },
);

function TabsList({
  children,
  className,
  variant = "default",
  ...props
}: TabsPrimitive.List.Props & VariantProps<typeof tabsListVariants>) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      data-variant={variant}
      className={cn(tabsListVariants({ variant }), className)}
      {...props}
    >
      {children}
      <TabsPrimitive.Indicator
        aria-hidden="true"
        data-slot="tabs-indicator"
        className={cn(
          "pointer-events-none absolute left-0 top-0 -z-10 h-(--active-tab-height) w-(--active-tab-width) translate-x-(--active-tab-left) translate-y-(--active-tab-top) transition-[translate,width,height] data-[activation-direction=none]:transition-none duration-(--duration-base) ease-(--ease-glide) motion-reduce:transition-none",
          variant === "line"
            ? "bg-primary data-[orientation=horizontal]:h-0.5 data-[orientation=horizontal]:translate-y-[calc(var(--active-tab-top)+var(--active-tab-height)-2px)] data-[orientation=vertical]:w-0.5 data-[orientation=vertical]:translate-x-[calc(var(--active-tab-left)+var(--active-tab-width)-2px)]"
            : "rounded-md bg-raised shadow-xs ring-1 ring-strong",
        )}
      />
    </TabsPrimitive.List>
  );
}

function TabsTrigger({ className, ...props }: TabsPrimitive.Tab.Props) {
  const panelId = React.useContext(PanelIdsContext)?.ids.get(props.value);
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-trigger"
      {...(panelId === undefined ? {} : { "aria-controls": panelId })}
      className={cn(
        "relative inline-flex min-h-7 items-center justify-center gap-2 rounded-md px-3 text-sm font-medium text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50 data-active:font-bold data-active:text-ink data-[orientation=vertical]:w-full data-[orientation=vertical]:justify-start data-[orientation=vertical]:px-2 group-data-[variant=line]/tabs-list:min-h-11 group-data-[variant=line]/tabs-list:data-active:text-primary [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    />
  );
}

function TabsContent({
  className,
  id,
  value,
  ref,
  ...props
}: TabsPrimitive.Panel.Props & { ref?: React.Ref<HTMLDivElement> }) {
  const register = React.useContext(PanelIdsContext)?.register;
  // A callback ref follows the panel element exactly: Base UI unmounts an
  // inactive panel unless keepMounted, and its trigger must then carry no
  // reference to it.
  const trackPanel = React.useCallback(
    (node: HTMLDivElement | null) => {
      if (node === null || id === undefined || register === undefined) return;
      return register(value, id);
    },
    [id, value, register],
  );
  const panelRef = React.useMemo(() => mergeRefs(ref, trackPanel), [ref, trackPanel]);
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-content"
      {...(id === undefined ? {} : { id })}
      value={value}
      ref={panelRef}
      className={cn(
        "min-w-0 flex-1 text-base focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        className,
      )}
      {...props}
    />
  );
}

function mergeRefs<T>(...refs: (React.Ref<T> | undefined)[]): React.RefCallback<T> {
  return (node) => {
    const cleanups = refs.map((ref) => {
      if (typeof ref === "function") return ref(node);
      if (ref) (ref as React.RefObject<T | null>).current = node;
      return undefined;
    });
    return () => {
      refs.forEach((ref, i) => {
        const cleanup = cleanups[i];
        if (typeof cleanup === "function") cleanup();
        else if (typeof ref === "function") ref(null);
        else if (ref) (ref as React.RefObject<T | null>).current = null;
      });
    };
  };
}

export { Tabs, TabsContent, TabsList, TabsTrigger, tabsListVariants };
