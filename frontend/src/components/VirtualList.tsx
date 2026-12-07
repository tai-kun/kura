import { useCallback, useRef, useState } from "react";
import type { ReactNode } from "react";

interface VirtualListProps<T> {
  items: ReadonlyArray<T>;
  itemHeight: number;
  viewportHeight: number;
  overscan?: number;
  getKey: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => ReactNode;
  ariaLabel: string;
}

export function VirtualList<T>({
  items,
  itemHeight,
  viewportHeight,
  overscan = 4,
  getKey,
  renderItem,
  ariaLabel,
}: VirtualListProps<T>) {
  const [scrollTop, setScrollTop] = useState(0);
  const containerNodeRef = useRef<HTMLDivElement | null>(null);
  const rafRef = useRef<number | null>(null);
  const pendingTopRef = useRef(0);

  const safeItemHeight = Math.max(1, itemHeight);
  const totalHeight = items.length * safeItemHeight;
  const maxScrollTop = Math.max(0, totalHeight - viewportHeight);
  const effectiveScrollTop = Math.min(scrollTop, maxScrollTop);
  const visibleCount = Math.ceil(viewportHeight / safeItemHeight);
  const startIndex = Math.max(0, Math.floor(effectiveScrollTop / safeItemHeight) - overscan);
  const endIndex = Math.min(items.length, startIndex + visibleCount + overscan * 2);
  const offsetY = startIndex * safeItemHeight;

  const containerRef = useCallback((node: HTMLDivElement | null) => {
    containerNodeRef.current = node;
    return () => {
      containerNodeRef.current = null;
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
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
        const nextTop = Math.min(pendingTopRef.current, maxScrollTop);
        if (containerNodeRef.current && pendingTopRef.current > maxScrollTop) {
          containerNodeRef.current.scrollTop = nextTop;
        }
        setScrollTop(nextTop);
      });
    },
    [maxScrollTop],
  );

  return (
    <div
      ref={containerRef}
      role="list"
      tabIndex={0}
      aria-label={ariaLabel}
      onScroll={handleScroll}
      style={{
        height: Math.min(viewportHeight, Math.max(safeItemHeight, totalHeight)),
        overflowY: "auto",
        scrollbarGutter: "stable",
        position: "relative",
        contain: "strict",
      }}
    >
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
                  overflow: "hidden",
                  minWidth: 0,
                  boxSizing: "border-box",
                  borderBottom: "1px solid var(--border)",
                  paddingInline: 0,
                }}
              >
                {renderItem(item, index)}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
