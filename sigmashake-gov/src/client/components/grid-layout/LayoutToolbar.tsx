import {
	Check,
	Download,
	Pencil,
	Plus,
	RotateCcw,
	Save,
	Trash2,
	Upload,
	X,
} from "../../lib/icons";
import { useEffect, useRef, useState } from "react";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Input, Select } from "../ui/field";
import { Eyebrow } from "../ui/section-header";
import { Sheet } from "../ui/sheet";
import { Toast } from "../ui/toast";
import { PANEL_LABELS } from "./types";
import type { LayoutManager } from "./useLayoutManager";
import { after } from "../../lib/timers";

interface LayoutToolbarProps {
	manager: LayoutManager;
	isEditing: boolean;
	onToggleEditing: (next: boolean) => void;
}

function downloadLayoutJson(json: string): void {
	const blob = new Blob([json], { type: "application/json" });
	const url = URL.createObjectURL(blob);
	const ts = new Date().toISOString().slice(0, 10);
	const a = document.createElement("a");
	a.href = url;
	a.download = `ssg-layout-${ts}.json`;
	a.click();
	URL.revokeObjectURL(url);
}

function useToast(saveError: string | null | undefined) {
	const [toast, setToast] = useState<string | null>(null);

	useEffect(() => {
		if (saveError) setToast(saveError);
	}, [saveError]);

	useEffect(() => {
		if (!toast) return;
		const cancel = after(4000, () => setToast(null));
		return cancel;
	}, [toast]);

	return [toast, setToast] as const;
}

function LayoutPicker({
	manager,
}: {
	manager: LayoutManager;
}) {
	const { config, activeLayout, selectLayout } = manager;
	return (
		<div className="flex items-center gap-3 min-w-0">
			<Eyebrow as="span" className="shrink-0">layout</Eyebrow>
			<Select
				controlSize="sm"
				value={config.activeLayoutId}
				onChange={(e) => selectLayout(e.target.value)}
				className="min-w-0 font-mono text-[11px]"
				aria-label="Select layout"
			>
				<optgroup label="Built-in">
					{config.layouts
						.filter((l) => l.builtIn)
						.map((l) => (
							<option key={l.id} value={l.id}>
								{l.name}
							</option>
						))}
				</optgroup>
				{config.layouts.some((l) => !l.builtIn) && (
					<optgroup label="Your layouts">
						{config.layouts
							.filter((l) => !l.builtIn)
							.map((l) => (
								<option key={l.id} value={l.id}>
									{l.name}
								</option>
							))}
					</optgroup>
				)}
			</Select>
			{activeLayout.builtIn && (
				<Badge variant="outline" title="Built-in preset">
					built-in
				</Badge>
			)}
		</div>
	);
}

function AddPanelControl({
	parkedIds,
	addPanel,
}: {
	parkedIds: LayoutManager["parkedIds"];
	addPanel: LayoutManager["addPanel"];
}) {
	if (parkedIds.length === 0) {
		return (
			<span
				className="text-[11px] font-mono text-[var(--color-fg-3)] px-1"
				title="All panels are visible"
			>
				<Plus size={10} strokeWidth={2.25} />
			</span>
		);
	}
	return (
		<Select
			controlSize="sm"
			value=""
			onChange={(e) => {
				const id = e.target.value;
				if (id) addPanel(id as Parameters<typeof addPanel>[0]);
			}}
			className="font-mono text-[11px]"
			aria-label="Add panel"
			title="Add a parked panel back to the layout"
		>
			<option value="" disabled>
				+ Add panel
			</option>
			{parkedIds.map((id) => (
				<option key={id} value={id}>
					{PANEL_LABELS[id]}
				</option>
			))}
		</Select>
	);
}

interface EditControlsProps {
	manager: LayoutManager;
	fileInputRef: React.RefObject<HTMLInputElement | null>;
	onToggleEditing: (next: boolean) => void;
	onSaveAs: () => void;
	onRename: () => void;
	onDelete: () => void;
	onReset: () => void;
	onExport: () => void;
	onImportFile: (ev: React.ChangeEvent<HTMLInputElement>) => void;
}

function EditControls({
	manager,
	fileInputRef,
	onToggleEditing,
	onSaveAs,
	onRename,
	onDelete,
	onReset,
	onExport,
	onImportFile,
}: EditControlsProps) {
	const { activeLayout, canAddUserLayout, addPanel, parkedIds } = manager;
	return (
		<>
			<Button
				variant="secondary"
				size="sm"
				onClick={onSaveAs}
				disabled={!canAddUserLayout}
				title={
					canAddUserLayout
						? "Save the current arrangement as a new preset"
						: "Layout limit reached — delete one first"
				}
			>
				<Save size={11} strokeWidth={2.25} />
				Save as
			</Button>
			{!activeLayout.builtIn && (
				<>
					<Button variant="ghost" size="sm" onClick={onRename}>
						<Pencil size={11} strokeWidth={2.25} />
						Rename
					</Button>
					<Button variant="ghost" size="sm" onClick={onDelete}>
						<Trash2 size={11} strokeWidth={2.25} />
						Delete
					</Button>
				</>
			)}
			<Button
				variant="ghost"
				size="sm"
				onClick={onReset}
				title="Replace the current layout with the Default preset"
			>
				<RotateCcw size={11} strokeWidth={2.25} />
				Reset
			</Button>
			<Button
				variant="ghost"
				size="sm"
				onClick={onExport}
				title="Download current layouts as JSON"
			>
				<Download size={11} strokeWidth={2.25} />
				Export
			</Button>
			<Button
				variant="ghost"
				size="sm"
				onClick={() => fileInputRef.current?.click()}
				title="Load layouts from a JSON file"
			>
				<Upload size={11} strokeWidth={2.25} />
				Import
			</Button>
			<input
				ref={fileInputRef}
				type="file"
				accept="application/json,.json"
				onChange={onImportFile}
				className="hidden"
				aria-hidden
			/>
			<AddPanelControl parkedIds={parkedIds} addPanel={addPanel} />
			<Button variant="primary" size="sm" onClick={() => onToggleEditing(false)}>
				<Check size={11} strokeWidth={2.5} />
				Done
			</Button>
		</>
	);
}

export function LayoutToolbar({
	manager,
	isEditing,
	onToggleEditing,
}: LayoutToolbarProps) {
	const {
		activeLayout,
		saveError,
		saveAs,
		renameActive,
		deleteLayout,
		resetActive,
		exportConfig,
		importConfig,
	} = manager;

	const [saveAsOpen, setSaveAsOpen] = useState(false);
	const [saveAsName, setSaveAsName] = useState("");
	const [renameOpen, setRenameOpen] = useState(false);
	const [renameValue, setRenameValue] = useState(activeLayout.name);
	const [confirmReset, setConfirmReset] = useState(false);
	const [confirmDelete, setConfirmDelete] = useState(false);
	const fileInputRef = useRef<HTMLInputElement | null>(null);

	useEffect(() => {
		setRenameValue(activeLayout.name);
	}, [activeLayout.name]);

	const [toast, setToast] = useToast(saveError);

	function handleSaveAs() {
		if (!saveAsName.trim()) return;
		saveAs(saveAsName.trim());
		setSaveAsName("");
		setSaveAsOpen(false);
		setToast(`Saved "${saveAsName.trim()}"`);
	}

	function handleRename() {
		if (!renameValue.trim()) return;
		renameActive(renameValue.trim());
		setRenameOpen(false);
		setToast("Renamed");
	}

	function handleDelete() {
		const name = activeLayout.name;
		deleteLayout(activeLayout.id);
		setConfirmDelete(false);
		setToast(`Deleted "${name}"`);
	}

	function handleReset() {
		resetActive();
		setConfirmReset(false);
		setToast("Reset to default");
	}

	function handleExport() {
		downloadLayoutJson(exportConfig());
		setToast("Layout exported");
	}

	function handleImportFile(ev: React.ChangeEvent<HTMLInputElement>) {
		const file = ev.target.files?.[0];
		ev.target.value = "";
		if (!file) return;
		file
			.text()
			.then((text) => {
				const result = importConfig(text);
				setToast(result.message);
			})
			.catch(() => setToast("Import failed: could not read file"));
	}

	return (
		<div className="flex flex-wrap items-center justify-between gap-3 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] px-3 py-2">
			<LayoutPicker manager={manager} />

			<div className="flex items-center gap-1.5 shrink-0">
				{!isEditing ? (
					<Button
						variant="secondary"
						size="sm"
						onClick={() => onToggleEditing(true)}
					>
						<Pencil size={11} strokeWidth={2.25} />
						Edit layout
					</Button>
				) : (
					<EditControls
						manager={manager}
						fileInputRef={fileInputRef}
						onToggleEditing={onToggleEditing}
						onSaveAs={() => setSaveAsOpen(true)}
						onRename={() => {
							setRenameValue(activeLayout.name);
							setRenameOpen(true);
						}}
						onDelete={() => setConfirmDelete(true)}
						onReset={() => setConfirmReset(true)}
						onExport={handleExport}
						onImportFile={handleImportFile}
					/>
				)}
			</div>

			{saveAsOpen && (
				<InlineDialog
					title="Save layout as"
					value={saveAsName}
					placeholder="My dashboard"
					onChange={setSaveAsName}
					onConfirm={handleSaveAs}
					onCancel={() => {
						setSaveAsOpen(false);
						setSaveAsName("");
					}}
					confirmLabel="Save"
				/>
			)}
			{renameOpen && (
				<InlineDialog
					title="Rename layout"
					value={renameValue}
					placeholder={activeLayout.name}
					onChange={setRenameValue}
					onConfirm={handleRename}
					onCancel={() => setRenameOpen(false)}
					confirmLabel="Rename"
				/>
			)}
			{confirmReset && (
				<ConfirmDialog
					title="Reset this layout?"
					body="The current arrangement will be replaced with the Default preset. Saved layouts are not affected."
					confirmLabel="Reset"
					onConfirm={handleReset}
					onCancel={() => setConfirmReset(false)}
					destructive={false}
				/>
			)}
			{confirmDelete && (
				<ConfirmDialog
					title={`Delete "${activeLayout.name}"?`}
					body="This layout will be removed. You can always recreate it via Save as."
					confirmLabel="Delete"
					onConfirm={handleDelete}
					onCancel={() => setConfirmDelete(false)}
					destructive
				/>
			)}
			{toast && (
				<Toast position="bottom-center" className="font-mono text-[11px]">
					{toast}
				</Toast>
			)}
		</div>
	);
}

interface InlineDialogProps {
	title: string;
	value: string;
	placeholder: string;
	onChange: (v: string) => void;
	onConfirm: () => void;
	onCancel: () => void;
	confirmLabel: string;
}

function InlineDialog({
	title,
	value,
	placeholder,
	onChange,
	onConfirm,
	onCancel,
	confirmLabel,
}: InlineDialogProps) {
	return (
		<Sheet
			open
			onClose={onCancel}
			title={title}
			size="sm"
			footer={
				<>
					<Button variant="ghost" size="sm" onClick={onCancel}>
						<X size={11} strokeWidth={2.25} />
						Cancel
					</Button>
					<Button variant="primary" size="sm" onClick={onConfirm}>
						{confirmLabel}
					</Button>
				</>
			}
		>
			<Input
				controlSize="md"
				value={value}
				onChange={(e) => onChange(e.target.value)}
				placeholder={placeholder}
				aria-label={title}
				onKeyDown={(e) => {
					if (e.key !== "Enter") return;
					e.preventDefault();
					onConfirm();
				}}
				className="w-full font-mono"
			/>
		</Sheet>
	);
}

interface ConfirmDialogProps {
	title: string;
	body: string;
	confirmLabel: string;
	destructive: boolean;
	onConfirm: () => void;
	onCancel: () => void;
}

function ConfirmDialog({
	title,
	body,
	confirmLabel,
	destructive,
	onConfirm,
	onCancel,
}: ConfirmDialogProps) {
	return (
		<Sheet
			open
			onClose={onCancel}
			title={title}
			size="sm"
			footer={
				<>
					<Button variant="ghost" size="sm" onClick={onCancel}>
						Cancel
					</Button>
					<Button
						variant={destructive ? "danger" : "primary"}
						size="sm"
						onClick={onConfirm}
					>
						{confirmLabel}
					</Button>
				</>
			}
		>
			<p className="text-[12px] text-[var(--ds-text-secondary)] leading-relaxed">
				{body}
			</p>
		</Sheet>
	);
}
