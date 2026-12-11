import type { JSX } from "@solidjs/web";
import { For, Show, children, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

interface VirtualListProps<T> {
  items: ReadonlyArray<T>;
  itemHeight: number;
  viewportHeight: number;
  overscan?: number;
  fillHeight?: boolean;
  stickyHeader?: JSX.Element;
  emptyState?: JSX.Element;
  getKey: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => JSX.Element;
  ariaLabel: string;
  class?: string;
  itemClass?: string;
  horizontalScroll?: boolean;
  contentMinWidth?: string;
  resetScrollKey?: string;
}

const DEFAULT_STICKY_HEADER_HEIGHT = 36;

export function VirtualList<T>(props: VirtualListProps<T>) {
  const [scrollTop, setScrollTop] = createSignal(0);
  const [measuredHeight, setMeasuredHeight] = createSignal<number | null>(null);
  const [measuredHeaderHeight, setMeasuredHeaderHeight] = createSignal<number | null>(null);
  const [containerEl, setContainerEl] = createSignal<HTMLDivElement | null>(null);
  const [headerEl, setHeaderEl] = createSignal<HTMLDivElement | null>(null);

  let containerNode: HTMLDivElement | null = null;
  let rafId: number | null = null;
  let pendingTop = 0;

  const resolvedStickyHeader = children(() => props.stickyHeader);

  onCleanup(() => {
    if (rafId !== null) {
      cancelAnimationFrame(rafId);
      rafId = null;
    }
  });

  createEffect(
    () => props.resetScrollKey,
    () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      if (containerNode) {
        containerNode.scrollTop = 0;
        containerNode.scrollLeft = 0;
      }
      pendingTop = 0;
      setScrollTop(0);
    },
  );

  const safeItemHeight = createMemo(() => Math.max(1, props.itemHeight));
  const overscan = () => props.overscan ?? 4;
  const fillHeight = () => props.fillHeight ?? false;

  const effectiveViewportHeight = createMemo(() => {
    const measured = measuredHeight();
    return fillHeight() && measured !== null && measured > 0 ? measured : props.viewportHeight;
  });

  const headerHeight = createMemo(() => {
    if (!resolvedStickyHeader()) {
      return 0;
    }
    const measured = measuredHeaderHeight();
    return measured !== null && measured > 0 ? measured : DEFAULT_STICKY_HEADER_HEIGHT;
  });

  const rawListViewport = createMemo(() => Math.max(0, effectiveViewportHeight() - headerHeight()));
  const totalHeight = createMemo(() => props.items.length * safeItemHeight());
  const maxScrollTop = createMemo(() => Math.max(0, totalHeight() - rawListViewport()));
  const effectiveScrollTop = createMemo(() => Math.min(scrollTop(), maxScrollTop()));
  const visibleCount = createMemo(() =>
    Math.max(1, Math.ceil(rawListViewport() / safeItemHeight())),
  );
  const startIndex = createMemo(() =>
    Math.max(0, Math.floor(effectiveScrollTop() / safeItemHeight()) - overscan()),
  );
  const endIndex = createMemo(() =>
    Math.min(props.items.length, startIndex() + visibleCount() + overscan() * 2),
  );
  const offsetY = createMemo(() => startIndex() * safeItemHeight());

  const visibleSlice = createMemo(() => {
    const start = startIndex();
    const end = endIndex();
    const keys: Array<string> = [];
    const byKey = new Map<string, { item: T; index: number }>();
    const slice = props.items.slice(start, end);
    for (const [offset, item] of slice.entries()) {
      const index = start + offset;
      const key = props.getKey(item, index);
      keys.push(key);
      byKey.set(key, { item, index });
    }
    return { keys, byKey };
  });

  const visibleKeys = createMemo(() => visibleSlice().keys, {
    equals: (a, b) => a.length === b.length && a.every((k, i) => k === b[i]),
  });

  const updateSize = (height: number) => {
    const rounded = Math.round(height);
    if (rounded > 0) {
      setMeasuredHeight((prev) => (prev === rounded ? prev : rounded));
    }
  };

  const updateHeaderSize = (height: number) => {
    const rounded = Math.round(height);
    if (rounded > 0) {
      setMeasuredHeaderHeight((prev) => (prev === rounded ? prev : rounded));
    }
  };

  createEffect(
    () => [containerEl(), fillHeight()] as const,
    ([node, fill]) => {
      if (!node || !fill) {
        return;
      }
      if (node.clientHeight > 0) {
        updateSize(node.clientHeight);
      }
      if (typeof ResizeObserver === "undefined") {
        return;
      }
      const observer = new ResizeObserver((entries) => {
        const entry = entries[0];
        if (entry) {
          updateSize(entry.contentRect.height);
        }
      });
      observer.observe(node);
      return () => {
        observer.disconnect();
      };
    },
  );

  createEffect(
    () => headerEl(),
    (node) => {
      if (!node) {
        return;
      }
      const initialHeight = node.getBoundingClientRect().height;
      if (initialHeight > 0) {
        updateHeaderSize(initialHeight);
      }
      if (typeof ResizeObserver === "undefined") {
        return;
      }
      const observer = new ResizeObserver((entries) => {
        const entry = entries[0];
        if (entry) {
          updateHeaderSize(entry.contentRect.height);
        }
      });
      observer.observe(node);
      return () => {
        observer.disconnect();
      };
    },
  );

  const handleScroll = (e: Event & { currentTarget: HTMLDivElement }) => {
    pendingTop = e.currentTarget.scrollTop;
    if (rafId !== null) {
      return;
    }
    rafId = requestAnimationFrame(() => {
      rafId = null;
      const el = containerNode;
      const domMax = el ? Math.max(0, el.scrollHeight - el.clientHeight) : 0;
      const effectiveMax = Math.max(maxScrollTop(), domMax);
      const nextTop = Math.min(pendingTop, effectiveMax);
      if (el && pendingTop > effectiveMax) {
        el.scrollTop = nextTop;
      }
      setScrollTop(nextTop);
    });
  };

  const containerStyle = createMemo<JSX.CSSProperties>(() => {
    const base: JSX.CSSProperties = fillHeight()
      ? {
          height: "100%",
          flex: 1,
          "min-height": 0,
          "overflow-y": "auto",
          "scrollbar-gutter": "stable",
          position: "relative",
          contain: "layout style",
        }
      : {
          height: `${Math.min(props.viewportHeight, Math.max(safeItemHeight(), totalHeight() + headerHeight()))}px`,
          "overflow-y": "auto",
          "scrollbar-gutter": "stable",
          position: "relative",
          contain: resolvedStickyHeader() ? "layout style" : "strict",
        };
    if (props.horizontalScroll) {
      base["overflow-x"] = "auto";
    }
    return base;
  });

  const spacerStyle = createMemo<JSX.CSSProperties>(() => {
    const style: JSX.CSSProperties = {
      height: `${totalHeight()}px`,
      position: "relative",
    };
    if (props.contentMinWidth) {
      style["min-width"] = props.contentMinWidth;
    }
    return style;
  });

  const viewportSliceStyle = createMemo<JSX.CSSProperties>(() => {
    const style: JSX.CSSProperties = {
      position: "absolute",
      "inset-inline": 0,
      top: 0,
      transform: `translate3d(0, ${offsetY()}px, 0)`,
      "will-change": "transform",
    };
    if (props.contentMinWidth) {
      style["min-width"] = props.contentMinWidth;
    }
    return style;
  });

  return (
    <div
      ref={(el) => {
        containerNode = el;
        setContainerEl(el);
      }}
      class={props.class}
      role="list"
      tabindex={0}
      aria-label={props.ariaLabel}
      onScroll={handleScroll}
      style={containerStyle()}
    >
      <Show when={resolvedStickyHeader()}>
        <div
          ref={setHeaderEl}
          class="virtual-list-sticky-header"
          style={{ position: "sticky", top: 0, "z-index": 2 }}
        >
          {resolvedStickyHeader()}
        </div>
      </Show>
      <Show when={!(props.items.length === 0 && props.emptyState)} fallback={props.emptyState}>
        <div style={spacerStyle()}>
          <div style={viewportSliceStyle()}>
            <For each={visibleKeys()}>
              {(key) => {
                const entry = createMemo(() => visibleSlice().byKey.get(key), {
                  equals: (a, b) => a?.item === b?.item && a?.index === b?.index,
                });
                return (
                  <Show when={entry()}>
                    {(e) => (
                      <div
                        class={props.itemClass}
                        role="listitem"
                        aria-setsize={props.items.length}
                        aria-posinset={e().index + 1}
                        style={{
                          height: `${safeItemHeight()}px`,
                          display: "flex",
                          "align-items": "center",
                          overflow: "visible",
                          "min-width": 0,
                          "box-sizing": "border-box",
                          "border-bottom": "1px solid var(--border)",
                          "padding-inline": "4px",
                        }}
                      >
                        {props.renderItem(e().item, e().index)}
                      </div>
                    )}
                  </Show>
                );
              }}
            </For>
          </div>
        </div>
      </Show>
    </div>
  );
}
