import type { SVGProps } from 'react';

/**
 * A summary template: a file with a person, drawn as in the Atlas proposal (lucide's earlier `file-user`;
 * the current one has a heavier head and shoulders). Sized by its parent like a lucide icon.
 */
export function TemplateIcon(props: SVGProps<SVGSVGElement>) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width="24"
      height="24"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...props}
    >
      <path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />
      <path d="M14 2v4a2 2 0 0 0 2 2h4" />
      <circle cx="12" cy="14" r="2" />
      <path d="M8 19a4 4 0 0 1 8 0" />
    </svg>
  );
}
