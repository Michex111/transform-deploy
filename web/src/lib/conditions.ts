/**
 * Rules of the form "if <conditions> then <action>", shared by the firewall rules and the CDN routing rules. The editor is
 * driven by a schema (the attributes a rule can test and the actions it can take) so the two use one component.
 *
 * Conditions inside a group are ANDed; groups are ORed.
 */
export interface Operator {
  value: string;
  label: string;
  /** The value is a comma-separated list. */
  list?: boolean;
  /** No value is needed ("exists"). */
  bare?: boolean;
}

// The first six are the ones the reference dashboard lists first; the rest are what its list continues with.
export const OPERATORS: Operator[] = [
  { value: "eq", label: "Equals" },
  { value: "neq", label: "Does not equal" },
  { value: "in", label: "Is any of", list: true },
  { value: "nin", label: "Is not any of", list: true },
  { value: "contains", label: "Contains" },
  { value: "ncontains", label: "Does not contain" },
  { value: "starts", label: "Starts with" },
  { value: "ends", label: "Ends with" },
  { value: "regex", label: "Matches regex" },
  { value: "exists", label: "Exists", bare: true },
];
export const operatorOf = (v: string) => OPERATORS.find((o) => o.value === v);

export interface Attr {
  id: string;
  label: string;
  /** One line under the name in the picker ("Normalized URL path of the request excluding query"). */
  hint: string;
  /** Needs a name besides the value: a header, query parameter or cookie. */
  keyed?: boolean;
  placeholder?: string;
  /** The value is one of these (a method, an environment). */
  options?: string[];
}
export interface Condition {
  id: string;
  attr: string;
  op: string;
  value: string;
  key?: string;
}
export type Groups = Condition[][];

let n = 0;
export const newCondition = (attr: string): Condition => ({ id: `c${++n}`, attr, op: "eq", value: "" });

export function conditionError(c: Condition, attrs: Attr[]): string | undefined {
  const a = attrs.find((x) => x.id === c.attr);
  const op = operatorOf(c.op);
  if (!a || !op) return "Pick an attribute and an operator.";
  if (a.keyed && !c.key?.trim()) return `${a.label} needs a name.`;
  if (!op.bare && !c.value.trim()) return `${a.label} needs a value.`;
  if (op.value === "regex") {
    try {
      new RegExp(c.value);
    } catch {
      return `${a.label}: that is not a valid regular expression.`;
    }
  }
  return undefined;
}
export const groupsError = (g: Groups, attrs: Attr[]) => {
  if (g.length === 0 || g.every((x) => x.length === 0)) return "Add at least one condition.";
  for (const grp of g) for (const c of grp) { const e = conditionError(c, attrs); if (e) return e; }
  return undefined;
};

/** `Request Path equals /api` style text for a list row, groups joined with "or". */
export function describeGroups(g: Groups, attrs: Attr[]): string {
  const one = (c: Condition) => {
    const a = attrs.find((x) => x.id === c.attr);
    const op = operatorOf(c.op);
    return `${a?.label ?? c.attr}${c.key ? ` ${c.key}` : ""} ${op?.label.toLowerCase() ?? c.op}${op?.bare ? "" : ` ${c.value}`}`;
  };
  return g.map((grp) => grp.map(one).join(" and ")).join(" or ");
}

export interface ActionField {
  id: string;
  /** Short text before the input ("to", "with"). */
  label: string;
  placeholder?: string;
  options?: { value: string; label: string }[];
  default?: string;
  optional?: boolean;
}
export interface ActionDef {
  id: string;
  label: string;
  hint: string;
  fields: ActionField[];
}
export interface ActionValue {
  action: string;
  params: Record<string, string>;
}
export const defaultAction = (def: ActionDef): ActionValue => ({ action: def.id, params: Object.fromEntries(def.fields.map((f) => [f.id, f.default ?? f.options?.[0]?.value ?? ""])) });
export function actionError(v: ActionValue, defs: ActionDef[]): string | undefined {
  const d = defs.find((x) => x.id === v.action);
  if (!d) return "Pick an action.";
  for (const f of d.fields) if (!f.optional && !v.params[f.id]?.trim()) return `${d.label}: ${f.label} is required.`;
  return undefined;
}

/** Does one value satisfy a condition? (`actual` is the request's value for the condition's attribute.) */
export function testCondition(actual: string, c: Pick<Condition, "op" | "value">): boolean {
  const list = () => c.value.split(",").map((x) => x.trim()).filter(Boolean);
  switch (c.op) {
    case "eq": return actual === c.value;
    case "neq": return actual !== c.value;
    case "in": return list().includes(actual);
    case "nin": return !list().includes(actual);
    case "contains": return actual.includes(c.value);
    case "ncontains": return !actual.includes(c.value);
    case "starts": return actual.startsWith(c.value);
    case "ends": return actual.endsWith(c.value);
    case "regex":
      try {
        return new RegExp(c.value).test(actual);
      } catch {
        return false;
      }
    case "exists": return actual !== "";
    default: return false;
  }
}
/** Groups are ORed, the conditions in a group ANDed. No conditions at all matches everything. */
export function matchGroups(groups: Groups, get: (attr: string, c: Condition) => string): boolean {
  const live = groups.filter((g) => g.length > 0);
  return live.length === 0 || live.some((g) => g.every((c) => testCondition(get(c.attr, c), c)));
}
