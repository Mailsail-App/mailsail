import { createContext, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

/** What the shell offers the page inside it. */
export interface ShellFrame {
  /** Whether the page's side menu shows names, or icons only. */
  navOpen: boolean;
  toggleNav: () => void;
  /** The top bar's search area, where the page puts its own search. */
  searchSlot: HTMLElement | null;
}

export const ShellContext = createContext<ShellFrame>({ navOpen: true, toggleNav: () => {}, searchSlot: null });

export const useShell = () => useContext(ShellContext);

/** Renders its children into the top bar's search area. */
export function TopSearch({ children }: { children: ReactNode }) {
  const { searchSlot } = useShell();
  return searchSlot ? createPortal(children, searchSlot) : null;
}
