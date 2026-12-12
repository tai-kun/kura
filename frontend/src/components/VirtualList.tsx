import type { JSX } from "@solidjs/web";
import { For, Show, children, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

interface VirtualListProps<T> {
  items: ReadonlyArray<T>;
  itemHeight: number;
  viewportHeight: number;
  overscan?: number;
  fillHeight?: boolean;
  variableHeight?: boolean;
  estimateItemHeight?: (item: T, index: number) => number;
  measureKey?: (item: T, index: number) => string;
  stickyHeader?: JSX.Element;
  emptyState?: JSX.Element;
  getKey: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => JSX.Element;
  ariaLabel: string;
  class?: string;
  itemClass?: string;
  horizontalScroll?: boolean;
  bottomPadding?: number;
  contentMinWidth?: string;
  resetScrollKey?: string;
}

const DEFAULT_STICKY_HEADER_HEIGHT = 36;

function findStartIndex(offsets: Float64Array, scrollTop: number, count: number): number {
  if (count <= 0) {
    return 0;
  }
  let lo = 0;
  let hi = count - 1;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid + 1] <= scrollTop) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

function findEndIndex(offsets: Float64Array, bottom: number, count: number): number {
  if (count <= 0) {
    return 0;
  }
  let lo = 0;
  let hi = count;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid] < bottom) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

export function VirtualList<T>(props: VirtualListProps<T>) {
  const [scrollTop, setScrollTop] = createSignal(0);
  const [measuredHeight, setMeasuredHeight] = createSignal<number | null>(null);
  const [measuredHeaderHeight, setMeasuredHeaderHeight] = createSignal<number | null>(null);
  const [containerEl, setContainerEl] = createSignal<HTMLDivElement | null>(null);
  const [headerEl, setHeaderEl] = createSignal<HTMLDivElement | null>(null);
  const [heightsVersion, setHeightsVersion] = createSignal(0);

  let containerNode: HTMLDivElement | null = null;
  let rafId: number | null = null;
  let pendingTop = 0;
  let disposed = false;
  let heightFlushScheduled = false;

  const measuredHeights = new Map<string, number>();
  const elementMeasureKeys = new WeakMap<Element, string>();

  const scheduleHeightFlush = () => {
    if (heightFlushScheduled || disposed) {
      return;
    }
    heightFlushScheduled = true;
    queueMicrotask(() => {
      heightFlushScheduled = false;
      if (!disposed) {
        setHeightsVersion((v) => v + 1);
      }
    });
  };

  const itemObserver =
    typeof ResizeObserver !== "undefined"
      ? new ResizeObserver((entries) => {
          let changed = false;
          for (const entry of entries) {
            const key = elementMeasureKeys.get(entry.target);
            if (!key) {
              continue;
            }
            const boxSize = entry.borderBoxSize?.[0]?.blockSize;
            const rawHeight =
              boxSize && boxSize > 0 ? boxSize : entry.target.getBoundingClientRect().height;
            const rounded = Math.round(rawHeight);
            if (rounded > 0 && measuredHeights.get(key) !== rounded) {
              measuredHeights.set(key, rounded);
              changed = true;
            }
          }
          if (changed) {
            scheduleHeightFlush();
          }
        })
      : null;

  const resolvedStickyHeader = children(() => props.stickyHeader);

  onCleanup(() => {
    disposed = true;
    if (rafId !== null) {
      cancelAnimationFrame(rafId);
      rafId = null;
    }
    itemObserver?.disconnect();
  });

  const resetScrollKey = createMemo(() => props.resetScrollKey);
  let hasResetScrollKey = false;
  let lastResetScrollKey: string | undefined;

  createEffect(
    () => resetScrollKey(),
    (nextKey) => {
      if (!hasResetScrollKey) {
        hasResetScrollKey = true;
        lastResetScrollKey = nextKey;
        return;
      }
      if (nextKey === lastResetScrollKey) {
        return;
      }
      lastResetScrollKey = nextKey;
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
      if (measuredHeights.size > 0) {
        measuredHeights.clear();
        setHeightsVersion((v) => v + 1);
      }
    },
  );

  const safeItemHeight = createMemo(() => Math.max(1, props.itemHeight));
  const overscan = () => props.overscan ?? 4;
  const fillHeight = () => props.fillHeight ?? false;
  const variableHeight = () => props.variableHeight ?? false;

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

  const variableOffsets = createMemo<Float64Array | null>(() => {
    if (!variableHeight()) {
      return null;
    }
    heightsVersion();
    const items = props.items;
    const count = items.length;
    const offsets = new Float64Array(count + 1);
    const fallbackHeight = safeItemHeight();
    const estimate = props.estimateItemHeight;
    const getMeasureKey = props.measureKey ?? props.getKey;
    for (let i = 0; i < count; i += 1) {
      const item = items[i];
      const key = getMeasureKey(item, i);
      const cached = measuredHeights.get(key);
      const height =
        cached !== undefined ? cached : Math.max(1, estimate ? estimate(item, i) : fallbackHeight);
      offsets[i + 1] = offsets[i] + height;
    }
    return offsets;
  });

  const totalHeight = createMemo(() => {
    const offsets = variableOffsets();
    if (offsets) {
      return offsets.at(-1) ?? 0;
    }
    return props.items.length * safeItemHeight();
  });

  const bottomPadding = createMemo(() =>
    Math.max(0, props.bottomPadding ?? (props.horizontalScroll ? 24 : 0)),
  );

  const maxScrollTop = createMemo(() =>
    Math.max(0, totalHeight() + bottomPadding() - rawListViewport()),
  );
  const effectiveScrollTop = createMemo(() => Math.min(scrollTop(), maxScrollTop()));

  const range = createMemo(() => {
    const count = props.items.length;
    if (count === 0) {
      return { start: 0, end: 0, offsetY: 0 };
    }
    const offsets = variableOffsets();
    if (offsets) {
      const top = effectiveScrollTop();
      const rawStart = findStartIndex(offsets, top, count);
      const start = Math.max(0, rawStart - overscan());
      const rawEnd = findEndIndex(offsets, top + rawListViewport(), count);
      const end = Math.min(count, Math.max(rawStart + 1, rawEnd) + overscan());
      return { start, end, offsetY: offsets[start] };
    }
    const rowH = safeItemHeight();
    const visibleCount = Math.max(1, Math.ceil(rawListViewport() / rowH));
    const start = Math.max(0, Math.floor(effectiveScrollTop() / rowH) - overscan());
    const end = Math.min(count, start + visibleCount + overscan() * 2);
    return { start, end, offsetY: start * rowH };
  });

  const startIndex = () => range().start;
  const endIndex = () => range().end;
  const offsetY = () => range().offsetY;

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
          height: `${Math.min(props.viewportHeight, Math.max(safeItemHeight(), totalHeight() + bottomPadding() + headerHeight()))}px`,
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
      height: `${totalHeight() + bottomPadding()}px`,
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
                const currentMeasureKey = createMemo(() => {
                  const e = entry();
                  if (!e) {
                    return "";
                  }
                  return props.measureKey ? props.measureKey(e.item, e.index) : key;
                });
                let rowNode: HTMLDivElement | undefined;

                createEffect(
                  () => [variableHeight(), currentMeasureKey()] as const,
                  ([isVariable, mKey]) => {
                    if (!isVariable || !rowNode || !mKey) {
                      return;
                    }
                    elementMeasureKeys.set(rowNode, mKey);
                    const h = Math.round(rowNode.getBoundingClientRect().height);
                    if (h > 0 && measuredHeights.get(mKey) !== h) {
                      measuredHeights.set(mKey, h);
                      scheduleHeightFlush();
                    }
                  },
                );

                onCleanup(() => {
                  if (rowNode && itemObserver) {
                    itemObserver.unobserve(rowNode);
                  }
                });

                return (
                  <Show when={entry()}>
                    {(e) => (
                      <div
                        ref={(el) => {
                          if (rowNode && rowNode !== el && itemObserver) {
                            itemObserver.unobserve(rowNode);
                          }
                          rowNode = el;
                          if (variableHeight()) {
                            const mKey = currentMeasureKey();
                            if (mKey) {
                              elementMeasureKeys.set(el, mKey);
                            }
                            itemObserver?.observe(el);
                          }
                        }}
                        class={props.itemClass}
                        role="listitem"
                        aria-setsize={props.items.length}
                        aria-posinset={e().index + 1}
                        style={
                          variableHeight()
                            ? {
                                "min-height": `${safeItemHeight()}px`,
                                display: "flex",
                                "flex-direction": "column",
                                "align-items": "stretch",
                                overflow: "visible",
                                "min-width": 0,
                                "box-sizing": "border-box",
                                "border-bottom": "1px solid var(--border)",
                                "padding-inline": resolvedStickyHeader() ? "0" : "4px",
                              }
                            : {
                                height: `${safeItemHeight()}px`,
                                display: "flex",
                                "align-items": "center",
                                overflow: "visible",
                                "min-width": 0,
                                "box-sizing": "border-box",
                                "border-bottom": "1px solid var(--border)",
                                "padding-inline": resolvedStickyHeader() ? "0" : "4px",
                              }
                        }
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
