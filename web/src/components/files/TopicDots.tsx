import type { TopicInfo } from './filesModel';

/** Overlapping category dots of a file's topics; decorative (the names are in the text beside it). */
export function TopicDots({ topics, ringClass = 'ring-surface-container-low' }: { topics: TopicInfo[]; ringClass?: string }) {
    if (!topics.length) return null;
    return (
        <span aria-hidden="true" className="inline-flex">
            {topics.slice(0, 5).map((t, i) => (
                <i
                    key={t.id}
                    className={`block size-2.5 rounded-full ring-2 ${ringClass} ${i > 0 ? '-ms-[3px]' : ''}`}
                    style={{ background: t.color }}
                />
            ))}
        </span>
    );
}
