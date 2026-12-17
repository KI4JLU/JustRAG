import { memo } from 'react';
import { Circle, CircleCheck, CircleDot, type LucideIcon } from 'lucide-react';
import { ChainOfThoughtStep, Shimmer, type ChainOfThoughtStepStatus } from '@ki4jlu/design-system';
import type { AgentTodo } from '../../types';

const ICON: Record<AgentTodo['status'], LucideIcon> = { completed: CircleCheck, in_progress: CircleDot, pending: Circle };

export interface TodoListProps {
    todos: AgentTodo[];
    /** The turn works now: the task in progress reads its activeForm, as the live line. */
    live: boolean;
    /** The list's accessible name. */
    label: string;
    className?: string;
}

/**
 * The agent's task list (TodoWrite), one DS step per task: done tasks
 * checked and struck through, the task in progress marked — while the turn
 * works its present-continuous form shimmers as the log's live line — and
 * open tasks muted. Rows keep their place by index and never fade in, so an
 * update ticks a task off in place.
 */
export const TodoList = memo(function TodoList({ todos, live, label, className }: TodoListProps) {
    return (
        <div role="list" aria-label={label} className={`space-y-3 ${className ?? ''}`} data-testid="todo-list">
            {todos.map((todo, i) => {
                const running = live && todo.status === 'in_progress';
                const status: ChainOfThoughtStepStatus = todo.status === 'completed' ? 'complete' : running ? 'active' : 'pending';
                const text = running ? todo.activeForm : todo.content;
                const tone = todo.status === 'completed' ? 'text-on-surface-variant line-through'
                    : todo.status === 'in_progress' ? 'text-on-surface' : 'text-on-surface-variant';
                return (
                    <ChainOfThoughtStep key={i} role="listitem" data-todo-status={todo.status} icon={ICON[todo.status]} status={status} appear={false}
                        label={<span className={`block min-w-0 break-words ${tone}`}>{running ? <Shimmer as="span" duration={1.5}>{text}</Shimmer> : text}</span>} />
                );
            })}
        </div>
    );
});
