import { createList, isListAction, type ListAction, type ListState, listReducer } from "@/lib/reducers/list";
import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { setSlice } from "@/lib/reducers/slice";
import type { GlobalEgressEntry, GlobalEgressKind } from "@/lib/types";

export type EntryForm = {
  enabled: boolean;
  kind: GlobalEgressKind;
  value: string;
  note: string;
};

export const defaultForm = (): EntryForm => ({ enabled: true, kind: "domain", value: "", note: "" });

export type EntryEditor = {
  open: boolean;
  /** Entry being edited; null = creating a new one. */
  editing: GlobalEgressEntry | null;
  form: EntryForm;
};

export type EgressAllowlistPageState = {
  /** Entries list; `loaded` false until the first load settles. */
  list: ListState<GlobalEgressEntry>;
  editor: EntryEditor;
  requests: Requests<"save">;
};

export type EgressAllowlistPageAction =
  | ListAction<GlobalEgressEntry>
  | RequestAction<"save">
  | { type: "newEntryOpened" }
  | { type: "editEntryOpened"; entry: GlobalEgressEntry }
  | { type: "editorOpenChanged"; open: boolean }
  | { type: "formFieldChanged"; patch: Partial<EntryForm> };

export const initialEgressAllowlistPageState: EgressAllowlistPageState = {
  list: createList(),
  editor: { open: false, editing: null, form: defaultForm() },
  requests: createRequests(["save"]),
};

export function egressAllowlistPageReducer(
  state: EgressAllowlistPageState,
  action: EgressAllowlistPageAction,
): EgressAllowlistPageState {
  if (isListAction<GlobalEgressEntry>(action)) return setSlice(state, "list", listReducer(state.list, action));
  if (isRequestAction<"save">(action)) return setSlice(state, "requests", requestReducer(state.requests, action));
  switch (action.type) {
    case "newEntryOpened":
      return { ...state, editor: { open: true, editing: null, form: defaultForm() } };
    case "editEntryOpened": {
      const { enabled, kind, value, note } = action.entry;
      return { ...state, editor: { open: true, editing: action.entry, form: { enabled, kind, value, note } } };
    }
    case "editorOpenChanged":
      if (action.open === state.editor.open) return state;
      return { ...state, editor: { ...state.editor, open: action.open } };
    case "formFieldChanged":
      return { ...state, editor: { ...state.editor, form: { ...state.editor.form, ...action.patch } } };
  }
}
