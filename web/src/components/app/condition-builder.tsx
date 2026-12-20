import { ChevronDown, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Select } from "@/components/ui/select";
import { OPERATORS, defaultAction, newCondition, operatorOf, type ActionDef, type ActionValue, type Attr, type Condition, type Groups } from "@/lib/conditions";

const lead = "w-8 shrink-0 text-muted";
const box = "rounded-md bg-surface p-3 shadow-[0_0_0_1px_var(--ds-alpha-400)]";

function Row({ c, attrs, first, onChange, onRemove, canRemove }: { c: Condition; attrs: Attr[]; first: boolean; onChange: (c: Condition) => void; onRemove: () => void; canRemove: boolean }) {
  const a = attrs.find((x) => x.id === c.attr);
  const op = operatorOf(c.op);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className={lead}>{first ? "If" : "And"}</span>
      <Select label="Attribute" value={c.attr} onChange={(v) => onChange({ ...c, attr: v, value: "", key: undefined })} options={attrs.map((x) => ({ value: x.id, label: x.label, hint: x.hint }))} className="w-48 justify-between" />
      <Select label="Operator" value={c.op} onChange={(v) => onChange({ ...c, op: v })} options={OPERATORS.map((o) => ({ value: o.value, label: o.label }))} className="w-40 justify-between" />
      {a?.keyed && <Input aria-label="Name" placeholder="name" value={c.key ?? ""} onChange={(e) => onChange({ ...c, key: e.target.value })} wrapperClassName="w-32" />}
      {!op?.bare &&
        (a?.options && !op?.list ? (
          <Select label="Value" value={c.value || undefined} onChange={(v) => onChange({ ...c, value: v })} options={a.options.map((o) => ({ value: o, label: o }))} className="w-40 justify-between" />
        ) : (
          <Input aria-label="Value" placeholder={op?.list ? "a, b, c" : (a?.placeholder ?? "e.g. /api, /signup/new")} value={c.value} onChange={(e) => onChange({ ...c, value: e.target.value })} wrapperClassName="min-w-40 flex-1" className="font-mono" />
        ))}
      {canRemove && <Button variant="ghost" size="icon" aria-label="Remove condition" onClick={onRemove}><Trash2 strokeWidth={1.5} /></Button>}
    </div>
  );
}

/**
 * The "If" half of a rule. Each group is a box of conditions joined by AND; the AND button adds another condition, and its
 * ⌄ menu adds a whole new group (groups are joined by OR).
 */
export function ConditionBuilder({ attrs, groups, onChange }: { attrs: Attr[]; groups: Groups; onChange: (g: Groups) => void }) {
  const set = (gi: number, grp: Condition[]) => onChange(groups.map((g, i) => (i === gi ? grp : g)).filter((g) => g.length > 0));
  const first = attrs[0]!.id;
  return (
    <div className="space-y-3">
      {groups.map((grp, gi) => (
        <div key={grp[0]?.id ?? gi}>
          {gi > 0 && <div className="my-2 text-center text-xs font-medium text-muted">OR</div>}
          <div className={box}>
            <div className="space-y-2">
              {grp.map((c, ci) => (
                <Row key={c.id} c={c} attrs={attrs} first={ci === 0} canRemove={groups.length > 1 || grp.length > 1} onChange={(n) => set(gi, grp.map((x) => (x.id === c.id ? n : x)))} onRemove={() => set(gi, grp.filter((x) => x.id !== c.id))} />
              ))}
            </div>
            <div className="mt-3 flex justify-center">
              <div className="inline-flex">
                <Button variant="secondary" size="sm" className="rounded-r-none" onClick={() => set(gi, [...grp, newCondition(first)])}><Plus strokeWidth={1.5} /> AND</Button>
                <Menu>
                  <MenuTrigger asChild><Button variant="secondary" size="sm" aria-label="More ways to add" className="rounded-l-none border-l border-line"><ChevronDown strokeWidth={1.5} /></Button></MenuTrigger>
                  <MenuContent align="center">
                    <MenuItem onSelect={() => set(gi, [...grp, newCondition(first)])}>Add condition</MenuItem>
                    <MenuItem onSelect={() => onChange([...groups, [newCondition(first)]])}>Add condition group (OR)</MenuItem>
                  </MenuContent>
                </Menu>
              </div>
            </div>
          </div>
        </div>
      ))}
      {groups.length === 0 && <Button variant="secondary" onClick={() => onChange([[newCondition(first)]])}><Plus strokeWidth={1.5} /> Add condition</Button>}
    </div>
  );
}

/** The "Then" half: an action picker (name and one line each), then the fields that action needs, in a row. */
export function ActionBuilder({ actions, value, onChange, lead: word = "Then", onRemove }: { actions: ActionDef[]; value: ActionValue; onChange: (v: ActionValue) => void; lead?: string; onRemove?: () => void }) {
  const def = actions.find((a) => a.id === value.action);
  return (
    <div className={`${box} flex flex-wrap items-center gap-2`}>
      <span className={lead}>{word}</span>
      <Select label="Action" value={value.action} onChange={(id) => onChange(defaultAction(actions.find((a) => a.id === id)!))} options={actions.map((a) => ({ value: a.id, label: a.label, hint: a.hint }))} className="w-48 justify-between" />
      {def?.fields.map((f) => (
        <span key={f.id} className="flex items-center gap-2">
          <span className="text-muted">{f.label}</span>
          {f.options ? (
            <Select label={f.label} value={value.params[f.id]} onChange={(v) => onChange({ ...value, params: { ...value.params, [f.id]: v } })} options={f.options} className="w-40 justify-between" />
          ) : (
            <Input aria-label={f.label} placeholder={f.placeholder} value={value.params[f.id] ?? ""} onChange={(e) => onChange({ ...value, params: { ...value.params, [f.id]: e.target.value } })} wrapperClassName="w-56" className="font-mono" />
          )}
        </span>
      ))}
      {onRemove && <Button variant="ghost" size="icon" aria-label="Remove action" onClick={onRemove}><Trash2 strokeWidth={1.5} /></Button>}
    </div>
  );
}
