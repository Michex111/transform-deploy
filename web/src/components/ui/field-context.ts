import { createContext } from "react";

/** Lets the input inside a `Field` take the id its label points at. */
export const FieldContext = createContext<{ id: string; describedBy?: string; invalid?: boolean } | null>(null);
