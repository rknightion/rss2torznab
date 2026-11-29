"use client"

import * as React from "react"
import { Tabs as TabsPrimitive } from "@base-ui/react/tabs"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/utils"

// Base UI's Tabs.Panel always registers its own generated id for the
// trigger's aria-controls, so a supplied panel id leaves aria-controls
// pointing at nothing. TabsContent records a supplied id here while its panel
// element is mounted, and TabsTrigger passes it as aria-controls.
type PanelIds = {
  ids: ReadonlyMap<unknown, string>
  register: (value: unknown, id: string) => () => void
}

const PanelIdsContext = React.createContext<PanelIds | null>(null)

function usePanelIds(): PanelIds {
  const [ids, setIds] = React.useState<ReadonlyMap<unknown, string>>(
    () => new Map()
  )
  const register = React.useCallback((value: unknown, id: string) => {
    setIds((prev) => {
      if (prev.get(value) === id) return prev
      const next = new Map(prev)
      next.set(value, id)
      return next
    })
    return () =>
      setIds((prev) => {
        if (prev.get(value) !== id) return prev
        const next = new Map(prev)
        next.delete(value)
        return next
      })
  }, [])
  return React.useMemo(() => ({ ids, register }), [ids, register])
}

function Tabs({
  className,
  orientation = "horizontal",
  ...props
}: TabsPrimitive.Root.Props) {
  const panelIds = usePanelIds()
  return (
    <PanelIdsContext.Provider value={panelIds}>
      <TabsPrimitive.Root
        data-slot="tabs"
        orientation={orientation}
        className={cn(
          "group/tabs flex gap-2 data-[orientation=horizontal]:flex-col",
          className
        )}
        {...props}
      />
    </PanelIdsContext.Provider>
  )
}

const tabsListVariants = cva(
  "group/tabs-list inline-flex w-fit items-center justify-center rounded-lg p-[3px] text-muted-foreground group-data-[orientation=horizontal]/tabs:h-8 group-data-[orientation=vertical]/tabs:h-fit group-data-[orientation=vertical]/tabs:flex-col data-[variant=line]:rounded-none",
  {
    variants: {
      variant: {
        default: "bg-muted",
        line: "gap-1 bg-transparent",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function TabsList({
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
    />
  )
}

function TabsTrigger({ className, ...props }: TabsPrimitive.Tab.Props) {
  const panelId = React.useContext(PanelIdsContext)?.ids.get(props.value)
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-trigger"
      {...(panelId === undefined ? {} : { "aria-controls": panelId })}
      className={cn(
        "relative inline-flex h-[calc(100%-1px)] flex-1 items-center justify-center gap-1.5 rounded-md border border-transparent px-1.5 py-0.5 text-sm font-medium whitespace-nowrap text-muted-foreground transition-all group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start hover:text-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50 has-data-[icon=inline-end]:pr-1 has-data-[icon=inline-start]:pl-1 aria-disabled:pointer-events-none aria-disabled:opacity-50 dark:hover:text-foreground group-data-[variant=default]/tabs-list:data-active:shadow-sm group-data-[variant=line]/tabs-list:data-active:shadow-none [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        "group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:data-active:bg-transparent dark:group-data-[variant=line]/tabs-list:data-active:border-transparent dark:group-data-[variant=line]/tabs-list:data-active:bg-transparent",
        "data-active:bg-background data-active:text-foreground dark:data-active:border-input dark:data-active:bg-input/30 dark:data-active:text-foreground",
        "after:absolute after:bg-foreground after:opacity-0 after:transition-opacity group-data-[orientation=horizontal]/tabs:after:inset-x-0 group-data-[orientation=horizontal]/tabs:after:bottom-[-5px] group-data-[orientation=horizontal]/tabs:after:h-0.5 group-data-[orientation=vertical]/tabs:after:inset-y-0 group-data-[orientation=vertical]/tabs:after:-right-1 group-data-[orientation=vertical]/tabs:after:w-0.5 group-data-[variant=line]/tabs-list:data-active:after:opacity-100",
        className
      )}
      {...props}
    />
  )
}

function TabsContent({
  className,
  id,
  value,
  ref,
  ...props
}: TabsPrimitive.Panel.Props & { ref?: React.Ref<HTMLDivElement> }) {
  const register = React.useContext(PanelIdsContext)?.register
  // A callback ref follows the panel element exactly: Base UI unmounts an
  // inactive panel unless keepMounted, and its trigger must then carry no
  // reference to it.
  const trackPanel = React.useCallback(
    (node: HTMLDivElement | null) => {
      if (node === null || id === undefined || register === undefined) return
      return register(value, id)
    },
    [id, value, register]
  )
  const panelRef = React.useMemo(() => mergeRefs(ref, trackPanel), [ref, trackPanel])
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-content"
      {...(id === undefined ? {} : { id })}
      value={value}
      ref={panelRef}
      className={cn("flex-1 text-sm outline-none", className)}
      {...props}
    />
  )
}

function mergeRefs<T>(
  ...refs: (React.Ref<T> | ((node: T | null) => void | (() => void)) | undefined)[]
): React.RefCallback<T> {
  return (node) => {
    const cleanups = refs.map((ref) => {
      if (typeof ref === "function") return ref(node)
      if (ref) (ref as React.RefObject<T | null>).current = node
      return undefined
    })
    return () => {
      refs.forEach((ref, i) => {
        const cleanup = cleanups[i]
        if (typeof cleanup === "function") cleanup()
        else if (typeof ref === "function") ref(null)
        else if (ref) (ref as React.RefObject<T | null>).current = null
      })
    }
  }
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants }
