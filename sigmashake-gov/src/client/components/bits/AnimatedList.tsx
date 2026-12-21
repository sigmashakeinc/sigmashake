import {
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
	type Dispatch,
	type KeyboardEvent,
	type MouseEventHandler,
	type ReactNode,
	type RefObject,
	type SetStateAction,
	type UIEvent,
} from "react";
import { animate } from "../../lib/anima";
import { hasIntersectionObserver } from "./lib/dom-guards";

interface AnimatedItemProps {
	children: ReactNode;
	delay?: number;
	index: number;
	onMouseEnter?: MouseEventHandler<HTMLDivElement>;
	onClick?: MouseEventHandler<HTMLDivElement>;
}

function AnimatedItem({
	children,
	delay = 0,
	index,
	onMouseEnter,
	onClick,
}: AnimatedItemProps) {
	const ref = useRef<HTMLDivElement>(null);

	useEffect(() => {
		const el = ref.current;
		if (!el) return;
		if (!hasIntersectionObserver()) {
			el.style.opacity = "1";
			el.style.transform = "scale(1)";
			return;
		}
		const observer = new IntersectionObserver(
			(entries) => {
				const entry = entries[0];
				if (!entry) return;
				if (entry.isIntersecting) {
					animate(el, {
						scale: [0.7, 1],
						opacity: [0, 1],
						duration: 200,
						delay: delay * 1000,
					});
				} else {
					el.style.opacity = "0";
					el.style.transform = "scale(0.7)";
				}
			},
			{ threshold: 0.5 },
		);
		observer.observe(el);
		return () => observer.disconnect();
	}, [delay]);

	return (
		<div
			ref={ref}
			data-index={index}
			onMouseEnter={onMouseEnter}
			onClick={onClick}
			className="mb-4 cursor-pointer"
			style={{ opacity: 0, transform: "scale(0.7)" }}
		>
			{children}
		</div>
	);
}

interface AnimatedListProps<T = string> {
	items?: T[];
	renderItem?: (item: T, index: number, selected: boolean) => ReactNode;
	itemKey?: (item: T, index: number) => string | number;
	onItemSelect?: (item: T, index: number) => void;
	showGradients?: boolean;
	enableArrowNavigation?: boolean;
	className?: string;
	itemClassName?: string;
	displayScrollbar?: boolean;
	initialSelectedIndex?: number;
	maxHeight?: string | number;
}

const DEFAULT_ITEMS = Array.from(
	{ length: 15 },
	(_, i) => `Item ${i + 1}`,
);

function defaultRenderItem<T>(item: T): ReactNode {
	return <p className="text-[var(--ds-text-primary)] m-0">{String(item)}</p>;
}

function keyAction(e: { key: string; shiftKey: boolean }) {
	if (e.key === "ArrowDown" || (e.key === "Tab" && !e.shiftKey)) return "next";
	if (e.key === "ArrowUp" || (e.key === "Tab" && e.shiftKey)) return "prev";
	if (e.key === "Enter") return "select";
	return null;
}

function scrollTargetFor(
	container: HTMLElement,
	selectedItem: HTMLElement,
): ScrollToOptions | null {
	const extraMargin = 50;
	const containerScrollTop = container.scrollTop;
	const containerHeight = container.clientHeight;
	const itemTop = selectedItem.offsetTop;
	const itemBottom = itemTop + selectedItem.offsetHeight;
	if (itemTop < containerScrollTop + extraMargin) {
		return { top: itemTop - extraMargin, behavior: "smooth" };
	}
	if (itemBottom > containerScrollTop + containerHeight - extraMargin) {
		return {
			top: itemBottom - containerHeight + extraMargin,
			behavior: "smooth",
		};
	}
	return null;
}

function gradientOpacities(
	scrollTop: number,
	scrollHeight: number,
	clientHeight: number,
) {
	const bottomDistance = scrollHeight - (scrollTop + clientHeight);
	return {
		top: Math.min(scrollTop / 50, 1),
		bottom: scrollHeight <= clientHeight ? 0 : Math.min(bottomDistance / 50, 1),
	};
}

function ListGradients({ top, bottom }: { top: number; bottom: number }) {
	return (
		<>
			<div
				className="absolute top-0 left-0 right-0 h-[50px] bg-gradient-to-b from-[var(--ds-bg-canvas)] to-transparent pointer-events-none transition-opacity duration-300 ease"
				style={{ opacity: top }}
			/>
			<div
				className="absolute bottom-0 left-0 right-0 h-[100px] bg-gradient-to-t from-[var(--ds-bg-canvas)] to-transparent pointer-events-none transition-opacity duration-300 ease"
				style={{ opacity: bottom }}
			/>
		</>
	);
}

interface KeyboardOpts<T> {
	listRef: RefObject<HTMLDivElement | null>;
	items: T[];
	enableArrowNavigation: boolean;
	selectedIndex: number;
	setSelectedIndex: Dispatch<SetStateAction<number>>;
	onItemSelect: ((item: T, index: number) => void) | undefined;
}

function selectCurrent<T>(
	e: KeyboardEvent<HTMLDivElement>,
	items: T[],
	selectedIndex: number,
	onItemSelect: ((item: T, index: number) => void) | undefined,
): void {
	if (selectedIndex < 0 || selectedIndex >= items.length) return;
	e.preventDefault();
	const item = items[selectedIndex];
	if (item !== undefined) onItemSelect?.(item, selectedIndex);
}

function useListKeyboard<T>(opts: KeyboardOpts<T>) {
	const {
		listRef,
		items,
		enableArrowNavigation,
		selectedIndex,
		setSelectedIndex,
		onItemSelect,
	} = opts;
	const [keyboardNav, setKeyboardNav] = useState<boolean>(false);

	const handleKeyDown = useCallback(
		(e: KeyboardEvent<HTMLDivElement>) => {
			if (!enableArrowNavigation) return;
			const action = keyAction(e);
			if (action === "select") {
				selectCurrent(e, items, selectedIndex, onItemSelect);
				return;
			}
			if (action === null) return;
			e.preventDefault();
			setKeyboardNav(true);
			setSelectedIndex((prev) =>
				action === "next"
					? Math.min(prev + 1, items.length - 1)
					: Math.max(prev - 1, 0),
			);
		},
		[enableArrowNavigation, items, selectedIndex, onItemSelect, setSelectedIndex],
	);

	useEffect(() => {
		if (!keyboardNav || selectedIndex < 0 || !listRef.current) return;
		const container = listRef.current;
		const selectedItem = container.querySelector<HTMLElement>(
			`[data-index="${selectedIndex}"]`,
		);
		const target = selectedItem && scrollTargetFor(container, selectedItem);
		if (target) container.scrollTo(target);
		setKeyboardNav(false);
	}, [selectedIndex, keyboardNav, listRef]);

	return handleKeyDown;
}

function useScrollFades() {
	const [top, setTop] = useState<number>(0);
	const [bottom, setBottom] = useState<number>(1);
	const handleScroll = (e: UIEvent<HTMLDivElement>) => {
		const { scrollTop, scrollHeight, clientHeight } =
			e.target as HTMLDivElement;
		const fade = gradientOpacities(scrollTop, scrollHeight, clientHeight);
		setTop(fade.top);
		setBottom(fade.bottom);
	};
	return { top, bottom, handleScroll };
}

interface AnimatedListBodyProps<T> extends AnimatedListProps<T> {
	showGradients: boolean;
	enableArrowNavigation: boolean;
	className: string;
	itemClassName: string;
	displayScrollbar: boolean;
	initialSelectedIndex: number;
	maxHeight: string | number;
}

export default function AnimatedList<T = string>(props: AnimatedListProps<T>) {
	const {
		showGradients = true,
		enableArrowNavigation = true,
		className = "",
		itemClassName = "",
		displayScrollbar = true,
		initialSelectedIndex = -1,
		maxHeight = "400px",
	} = props;
	return (
		<AnimatedListBody
			{...props}
			showGradients={showGradients}
			enableArrowNavigation={enableArrowNavigation}
			className={className}
			itemClassName={itemClassName}
			displayScrollbar={displayScrollbar}
			initialSelectedIndex={initialSelectedIndex}
			maxHeight={maxHeight}
		/>
	);
}

function AnimatedListBody<T>({
	items,
	renderItem,
	itemKey,
	onItemSelect,
	showGradients,
	enableArrowNavigation,
	className,
	itemClassName,
	displayScrollbar,
	initialSelectedIndex,
	maxHeight,
}: AnimatedListBodyProps<T>) {
	const resolvedMaxHeight =
		typeof maxHeight === "number" ? `${maxHeight}px` : maxHeight;
	const resolvedItems = items ?? (DEFAULT_ITEMS as unknown as T[]);
	const resolveRenderItem = renderItem ?? defaultRenderItem<T>;
	const listRef = useRef<HTMLDivElement>(null);
	const [selectedIndex, setSelectedIndex] = useState<number>(
		initialSelectedIndex,
	);
	const handleItemMouseEnter = useCallback((index: number) => {
		setSelectedIndex(index);
	}, []);

	const handleItemClick = useCallback(
		(item: T, index: number) => {
			setSelectedIndex(index);
			onItemSelect?.(item, index);
		},
		[onItemSelect],
	);

	const fades = useScrollFades();
	const handleKeyDown = useListKeyboard({
		listRef,
		items: resolvedItems,
		enableArrowNavigation,
		selectedIndex,
		setSelectedIndex,
		onItemSelect,
	});

	const scrollbarClassName = useMemo(
		() =>
			displayScrollbar
				? "[&::-webkit-scrollbar]:w-[8px] [&::-webkit-scrollbar-track]:bg-[var(--ds-bg-canvas)] [&::-webkit-scrollbar-thumb]:bg-[var(--ds-border-strong)] [&::-webkit-scrollbar-thumb]:rounded-[4px]"
				: "scrollbar-hide",
		[displayScrollbar],
	);

	return (
		<div className={`relative w-full ${className}`}>
			<div
				ref={listRef}
				tabIndex={0}
				onKeyDown={handleKeyDown}
				className={`overflow-y-auto p-4 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--ds-link)]/50 ${scrollbarClassName}`}
				onScroll={fades.handleScroll}
				style={{
					maxHeight: resolvedMaxHeight,
					scrollbarWidth: displayScrollbar ? "thin" : "none",
					scrollbarColor: "var(--ds-border-strong) var(--ds-bg-canvas)",
				}}
			>
				{resolvedItems.map((item, index) => {
					const selected = selectedIndex === index;
					return (
						<AnimatedItem
							key={itemKey ? itemKey(item, index) : index}
							delay={0.1}
							index={index}
							onMouseEnter={() => handleItemMouseEnter(index)}
							onClick={() => handleItemClick(item, index)}
						>
							<div
								className={`p-4 bg-[var(--ds-bg-subtle)] rounded-lg ${selected ? "bg-[var(--ds-bg-subtle)]" : ""} ${itemClassName}`}
							>
								{resolveRenderItem(item, index, selected)}
							</div>
						</AnimatedItem>
					);
				})}
			</div>
			{showGradients && (
				<ListGradients
					top={fades.top}
					bottom={fades.bottom}
				/>
			)}
		</div>
	);
}
