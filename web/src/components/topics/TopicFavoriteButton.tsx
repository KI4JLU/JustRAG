import { Star } from 'lucide-react';
import { Button } from '@ki4jlu/design-system';

interface TopicFavoriteButtonProps {
  favorite?: boolean;
  t: (key: string) => string;
  onClick: (event: React.MouseEvent<HTMLButtonElement>) => void;
  disabled?: boolean;
  className?: string;
}

export function TopicFavoriteButton({ favorite, t, onClick, disabled, className }: TopicFavoriteButtonProps) {
  const label = favorite ? t('removeFavorite') : t('addFavorite');
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={label}
      aria-pressed={!!favorite}
      title={label}
      className={className}
      disabled={disabled}
      onClick={event => {
        event.stopPropagation();
        onClick(event);
      }}
    >
      <Star size={16} aria-hidden="true" fill={favorite ? 'currentColor' : 'none'} />
    </Button>
  );
}
