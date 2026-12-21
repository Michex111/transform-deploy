import { Maximize2, MoreHorizontal, X } from "lucide-react";
import { Dialog } from "radix-ui";
import { useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/components/ui/menu";
import { Sparkline } from "./sparkline";

export interface TopRow {
  key: string;
  label: string;
  count: number;
  /** A trend drawn beside the count. */
  series?: number[];
  /** Something before the label (a country flag). */
  lead?: ReactNode;
}
export interface RowAction {
  label: string;
  onSelect: () => void;
}

function Rows({ rows, actions }: { rows: TopRow[]; actions?: (r: TopRow) => RowAction[] }) {
  return (
    <ul>
      {rows.map((r) => (
        <li key={r.key} className="flex h-11 items-center gap-3 px-4">
          {r.lead}
          <span title={r.label} className="min-w-0 flex-1 truncate font-mono text-[13px]">{r.label}</span>
          <span className="flex w-24 items-center gap-1 rounded-md bg-active px-2">
            <span className="num font-medium">{r.count}</span>
            {r.series && <span className="h-6 min-w-0 flex-1 overflow-hidden [&>div]:!h-6"><Sparkline data={r.series.map((v) => ({ v }))} dataKey="v" /></span>}
          </span>
          {actions && (
            <Menu>
              <MenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`Actions for ${r.label}`}><MoreHorizontal strokeWidth={1.5} /></Button></MenuTrigger>
              <MenuContent>{actions(r).map((a) => <MenuItem key={a.label} onSelect={a.onSelect}>{a.label}</MenuItem>)}</MenuContent>
            </Menu>
          )}
        </li>
      ))}
    </ul>
  );
}

/** A "Top …" card: the biggest values of a dimension with a count and trend, a ··· menu per row, and ⤢ to see them all. */
export function TopNCard({ title, rows, limit = 5, actions, empty = "No data in this time range" }: { title: string; rows: TopRow[]; limit?: number; actions?: (r: TopRow) => RowAction[]; empty?: ReactNode }) {
  const [all, setAll] = useState(false);
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {rows.length > limit && <Button variant="ghost" size="icon" aria-label={`Expand ${title}`} onClick={() => setAll(true)}><Maximize2 strokeWidth={1.5} /></Button>}
      </CardHeader>
      {rows.length === 0 ? <div className="px-4 pb-6 pt-2 text-center text-muted">{empty}</div> : <Rows rows={rows.slice(0, limit)} actions={actions} />}
      <Dialog.Root open={all} onOpenChange={setAll}>
        <Dialog.Portal>
          <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
          <Dialog.Content className="td-dialog fixed left-1/2 top-[10vh] z-50 max-h-[80vh] w-[min(640px,calc(100vw-32px))] -translate-x-1/2 overflow-auto rounded-lg bg-surface py-2 shadow-popover outline-none">
            <div className="flex items-center justify-between px-4 py-2">
              <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
              <Dialog.Close asChild><Button variant="ghost" size="icon" aria-label="Close"><X strokeWidth={1.5} /></Button></Dialog.Close>
            </div>
            <Dialog.Description className="sr-only">All rows of {title}</Dialog.Description>
            <Rows rows={rows} actions={actions} />
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </Card>
  );
}
