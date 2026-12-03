import { createList, isListAction, type ListAction, type ListState, listReducer } from "@/lib/reducers/list";
import {
  createPagination,
  isPaginationAction,
  type Pagination,
  type PaginationAction,
  paginationReducer,
  toFirstPage,
} from "@/lib/reducers/pagination";
import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { mergePatch, setSlice } from "@/lib/reducers/slice";
import type { KnowledgeItem, KnowledgeType } from "@/lib/types";

/** List filters: type/tag are server-side; search is debounced into query before it is sent. */
export type KnowledgeFilters = {
  type: "all" | KnowledgeType;
  tag: string;
  search: string;
  query: string;
};

export type KnowledgeRequestKey = "save" | "delete";

/** The create/edit dialog's buffer. editingId is null while creating. tagsText is the raw
 * comma-separated input; it is split into KnowledgeItemInput.tags only on submit. */
export type KnowledgeFormState = {
  open: boolean;
  editingId: number | null;
  type: KnowledgeType;
  title: string;
  tagsText: string;
  content: string;
  source: string;
};

export type KnowledgePageState = {
  filters: KnowledgeFilters;
  list: ListState<KnowledgeItem>;
  pagination: Pagination;
  requests: Requests<KnowledgeRequestKey>;
  form: KnowledgeFormState;
  deleteTarget: KnowledgeItem | null;
};

export type KnowledgePageAction =
  | PaginationAction
  | ListAction<KnowledgeItem>
  | RequestAction<KnowledgeRequestKey>
  | { type: "filterChanged"; patch: Partial<KnowledgeFilters> }
  | { type: "searchDebounced" }
  | { type: "formOpened"; item?: KnowledgeItem }
  | { type: "formClosed" }
  | { type: "formChanged"; patch: Partial<Omit<KnowledgeFormState, "open" | "editingId">> }
  | { type: "deleteTargetChanged"; item: KnowledgeItem | null };

export function createInitialFormState(): KnowledgeFormState {
  return {
    open: false,
    editingId: null,
    type: "vulnerability_report",
    title: "",
    tagsText: "",
    content: "",
    source: "",
  };
}

export function createInitialKnowledgePageState(): KnowledgePageState {
  return {
    filters: { type: "all", tag: "", search: "", query: "" },
    list: createList(),
    pagination: createPagination(20, 1),
    requests: createRequests(["save", "delete"]),
    form: createInitialFormState(),
    deleteTarget: null,
  };
}

function withFilters(state: KnowledgePageState, patch: Partial<KnowledgeFilters>): KnowledgePageState {
  const keys = Object.keys(patch) as (keyof KnowledgeFilters)[];
  if (keys.every((key) => patch[key] === undefined || patch[key] === state.filters[key])) return state;
  // A filter change always returns to page one: the previous page may no longer exist under the new filter.
  return { ...state, filters: { ...state.filters, ...patch }, pagination: toFirstPage(state.pagination) };
}

export function knowledgePageReducer(state: KnowledgePageState, action: KnowledgePageAction): KnowledgePageState {
  if (isPaginationAction(action)) return setSlice(state, "pagination", paginationReducer(state.pagination, action));
  if (isListAction<KnowledgeItem>(action)) return setSlice(state, "list", listReducer(state.list, action));
  if (isRequestAction<KnowledgeRequestKey>(action)) {
    return setSlice(state, "requests", requestReducer(state.requests, action));
  }
  switch (action.type) {
    case "filterChanged":
      return withFilters(state, action.patch);
    case "searchDebounced":
      return withFilters(state, { query: state.filters.search.trim() });
    case "formOpened":
      return {
        ...state,
        form: action.item
          ? {
              open: true,
              editingId: action.item.id,
              type: action.item.type,
              title: action.item.title,
              tagsText: action.item.tags.join(", "),
              content: action.item.content,
              source: action.item.source ?? "",
            }
          : { ...createInitialFormState(), open: true },
      };
    case "formClosed":
      return { ...state, form: createInitialFormState() };
    case "formChanged":
      return setSlice(state, "form", mergePatch<KnowledgeFormState>(state.form, action.patch));
    case "deleteTargetChanged":
      return { ...state, deleteTarget: action.item };
  }
}
