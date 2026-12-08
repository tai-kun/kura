import { useCallback, useRef, useState } from "react";
import type { ReactNode } from "react";

interface VirtualListProps<T> {
  items: ReadonlyArray<T>;
  itemHeight: number;
  viewportHeight: number;
  overscan?: number;
  fillHeight?: boolean;
  stickyHeader?: ReactNode;
  emptyState?: ReactNode;
  getKey: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => ReactNode;
  ariaLabel: string;
}

const DEFAULT_STICKY_HEADER_HEIGHT = 36;

export function VirtualList<T>({
  items,
  itemHeight,
  viewportHeight,
  overscan = 4,
  fillHeight = false,
  stickyHeader,
  emptyState,
  getKey,
  renderItem,
  ariaLabel,
}: VirtualListProps<T>) {
  const [scrollTop, setScrollTop] = useState(0);
  const [measuredHeight, setMeasuredHeight] = useState<number | null>(null);
  const [measuredHeaderHeight, setMeasuredHeaderHeight] = useState<number | null>(null);
  const containerNodeRef = useRef<HTMLDivElement | null>(null);
  const rafRef = useRef<number | null>(null);
  const pendingTopRef = useRef(0);

  const safeItemHeight = Math.max(1, itemHeight);
  const effectiveViewportHeight =
    fillHeight && measuredHeight !== null && measuredHeight > 0 ? measuredHeight : viewportHeight;
  const headerHeight = stickyHeader
    ? measuredHeaderHeight !== null && measuredHeaderHeight > 0
      ? measuredHeaderHeight
      : DEFAULT_STICKY_HEADER_HEIGHT
    : 0;
  const rawListViewport = Math.max(0, effectiveViewportHeight - headerHeight);
  const totalHeight = items.length * safeItemHeight;
  const maxScrollTop = Math.max(0, totalHeight - rawListViewport);
  const effectiveScrollTop = Math.min(scrollTop, maxScrollTop);
  const visibleCount = Math.max(1, Math.ceil(rawListViewport / safeItemHeight));
  const startIndex = Math.max(0, Math.floor(effectiveScrollTop / safeItemHeight) - overscan);
  const endIndex = Math.min(items.length, startIndex + visibleCount + overscan * 2);
  const offsetY = startIndex * safeItemHeight;

  const containerRef = useCallback(
    (node: HTMLDivElement | null) => {
      containerNodeRef.current = node;
      let observer: ResizeObserver | null = null;
      if (node && fillHeight) {
        const updateSize = (height: number) => {
          const rounded = Math.round(height);
          if (rounded > 0) {
            setMeasuredHeight((prev) => (prev === rounded ? prev : rounded));
          }
        };
        if (node.clientHeight > 0) {
          updateSize(node.clientHeight);
        }
        if (typeof ResizeObserver !== "undefined") {
          observer = new ResizeObserver((entries) => {
            const entry = entries[0];
            if (entry) {
              updateSize(entry.contentRect.height);
            }
          });
          observer.observe(node);
        }
      }
      return () => {
        observer?.disconnect();
        containerNodeRef.current = null;
        if (rafRef.current !== null) {
          cancelAnimationFrame(rafRef.current);
          rafRef.current = null;
        }
      };
    },
    [fillHeight],
  );

  const headerRef = useCallback((node: HTMLDivElement | null) => {
    let observer: ResizeObserver | null = null;
    if (node) {
      const updateHeaderSize = (height: number) => {
        const rounded = Math.round(height);
        if (rounded > 0) {
          setMeasuredHeaderHeight((prev) => (prev === rounded ? prev : rounded));
        }
      };
      const initialHeight = node.getBoundingClientRect().height;
      if (initialHeight > 0) {
        updateHeaderSize(initialHeight);
      }
      if (typeof ResizeObserver !== "undefined") {
        observer = new ResizeObserver((entries) => {
          const entry = entries[0];
          if (entry) {
            updateHeaderSize(entry.contentRect.height);
          }
        });
        observer.observe(node);
      }
    }
    return () => {
      observer?.disconnect();
    };
  }, []);

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      pendingTopRef.current = e.currentTarget.scrollTop;
      if (rafRef.current !== null) {
        return;
      }
      rafRef.current = requestAnimationFrame(() => {
        rafRef.current = null;
        const el = containerNodeRef.current;
        const domMax = el ? Math.max(0, el.scrollHeight - el.clientHeight) : 0;
        const effectiveMax = Math.max(maxScrollTop, domMax);
        const nextTop = Math.min(pendingTopRef.current, effectiveMax);
        if (el && pendingTopRef.current > effectiveMax) {
          el.scrollTop = nextTop;
        }
        setScrollTop(nextTop);
      });
    },
    [maxScrollTop],
  );

  const containerStyle = fillHeight
    ? {
        height: "100%",
        flex: 1,
        minHeight: 0,
        overflowY: "auto" as const,
        scrollbarGutter: "stable" as const,
        position: "relative" as const,
        contain: "layout style" as const,
      }
    : {
        height: Math.min(viewportHeight, Math.max(safeItemHeight, totalHeight + headerHeight)),
        overflowY: "auto" as const,
        scrollbarGutter: "stable" as const,
        position: "relative" as const,
        contain: stickyHeader ? ("layout style" as const) : ("strict" as const),
      };

  return (
    <div
      ref={containerRef}
      role="list"
      tabIndex={0}
      aria-label={ariaLabel}
      onScroll={handleScroll}
      style={containerStyle}
    >
      {stickyHeader && (
        <div
          ref={headerRef}
          className="virtual-list-sticky-header"
          style={{ position: "sticky", top: 0, zIndex: 2 }}
        >
          {stickyHeader}
        </div>
      )}
      {items.length === 0 && emptyState ? (
        emptyState
      ) : (
        <div style={{ height: totalHeight, position: "relative" }}>
          <div
            style={{
              position: "absolute",
              insetInline: 0,
              top: 0,
              transform: `translate3d(0, ${offsetY}px, 0)`,
              willChange: "transform",
            }}
          >
            {items.slice(startIndex, endIndex).map((item, offset) => {
              const index = startIndex + offset;
              return (
                <div
                  key={getKey(item, index)}
                  role="listitem"
                  aria-setsize={items.length}
                  aria-posinset={index + 1}
                  style={{
                    height: safeItemHeight,
                    display: "flex",
                    alignItems: "center",
                    overflow: "visible",
                    minWidth: 0,
                    boxSizing: "border-box",
                    borderBottom: "1px solid var(--border)",
                    paddingInline: 4,
                  }}
                >
                  {renderItem(item, index)}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
