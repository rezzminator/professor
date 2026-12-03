import type { ClientKeyEvent, ClientPointerEvent, ClientSurface, RenderElement } from 'claude-code';
import { MENU_REFRESH_MS, MENU_TICK_MS, menuFrame, menuKey, menuPointer, menuRefresh, menuRefreshStep, menuTick, menuViewStart, menuWheel, type MenuStep, type MenuView } from '../src/menu-keys';
import type { MenuProps } from '../src/menu-props';
import { menuScreen, menuView } from '../src/menu-view';

// The chat menu's drawing thread: wires the surface's keys, clicks, timers and posts to the pure functions of
// src/menu-keys.ts and src/menu-view.ts. Searching runs here, so a keystroke never waits on a process.

/** The size drawn to before the region's first layout, which reads 0 by 0. */
const FIRST_SIZE = { columns: 80, rows: 24 };

/** The props of the last drawing: the keys, clicks and timers act on what is on screen. */
let latest: MenuProps | undefined;

export default function MenuSurface(props: MenuProps, surface: ClientSurface<MenuView>): RenderElement {
  latest = props;
  const size = () => ({ columns: surface.columns || FIRST_SIZE.columns, rows: surface.rows || FIRST_SIZE.rows });
  const frameOf = (view: MenuView) => menuFrame(latest ?? props, view, size().rows);
  const apply = (view: MenuView, step: MenuStep) => {
    if (step.view !== view) surface.setState(step.view);
    if (step.post !== null) surface.post(step.post);
  };
  let view = surface.state;
  if (view === undefined) {
    view = menuViewStart(props, Date.now());
    surface.setState(view);
    surface.every(MENU_TICK_MS, () => {
      const now = surface.state;
      const next = now === undefined ? null : menuTick(now, frameOf(now), Date.now(), surface.isMotionReduced);
      if (next !== null) surface.setState(next);
    });
    surface.every(MENU_REFRESH_MS, () => { if (surface.state !== undefined) apply(surface.state, menuRefreshStep(surface.state, latest ?? props, Date.now())); });
    surface.post(menuRefresh(view, props));
  } else if (props.wheel !== view.wheel) {
    const turned = menuWheel(view, frameOf(view), Date.now());
    apply(view, turned);
    view = turned.view;
  }
  const shown = view;
  surface.onKey((event: ClientKeyEvent) => { const now = surface.state ?? shown; apply(now, menuKey(now, event, frameOf(now), Date.now())); });
  surface.onPointer((event: ClientPointerEvent) => { const now = surface.state ?? shown; apply(now, menuPointer(now, event, frameOf(now), Date.now())); });
  return menuView(surface.elements, menuScreen(frameOf(view), view, size(), Date.now(), surface.isMotionReduced));
}
