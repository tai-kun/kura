import { cleanup, fireEvent as solidFireEvent, render, screen } from "@solidjs/testing-library";
import { flush } from "solid-js";

export async function act(fn: () => void | Promise<void>): Promise<void> {
  await fn();
  flush();
  await Promise.resolve();
  flush();
}

type FireTarget = Parameters<typeof solidFireEvent.click>[0];
type FireOptions = Parameters<typeof solidFireEvent.click>[1];

function wrapEvent(
  fn: (element: FireTarget, options?: FireOptions) => boolean,
): (element: FireTarget, options?: FireOptions) => boolean {
  return (element, options) => {
    const res = fn(element, options);
    flush();
    return res;
  };
}

export const fireEvent = {
  blur: wrapEvent(solidFireEvent.blur),
  change: wrapEvent(solidFireEvent.change),
  click: wrapEvent(solidFireEvent.click),
  focus: wrapEvent(solidFireEvent.focus),
  input: wrapEvent(solidFireEvent.input),
  keyDown: wrapEvent(solidFireEvent.keyDown),
  keyUp: wrapEvent(solidFireEvent.keyUp),
  mouseDown: wrapEvent(solidFireEvent.mouseDown),
  mouseEnter: wrapEvent(solidFireEvent.mouseEnter),
  mouseLeave: wrapEvent(solidFireEvent.mouseLeave),
  mouseUp: wrapEvent(solidFireEvent.mouseUp),
  pointerDown: wrapEvent(solidFireEvent.pointerDown),
  pointerUp: wrapEvent(solidFireEvent.pointerUp),
  scroll: wrapEvent(solidFireEvent.scroll),
  submit: wrapEvent(solidFireEvent.submit),
};

export { cleanup, flush, render, screen };
