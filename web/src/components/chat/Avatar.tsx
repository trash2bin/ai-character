import { cn } from '../../lib/utils';

export const AVATAR_STATES = ['neutral', 'bright', 'calm', 'low', 'tired', 'tense'] as const;

export type AvatarState = (typeof AVATAR_STATES)[number];

const SIZES = [64, 256, 1024];

function sources(state: AvatarState) {
  return SIZES.map((size) => `/avatar/${state}${size === 1024 ? '' : `-${size}`}.webp ${size}w`).join(', ');
}

export function Avatar({
  state = 'neutral',
  px,
  className,
}: {
  state?: AvatarState;
  px: number;
  className?: string;
}) {
  return (
    <img
      src={`/avatar/${state}-${px <= 64 ? 64 : 256}.webp`}
      srcSet={sources(state)}
      sizes={`${px}px`}
      alt=""
      width={px}
      height={px}
      className={cn('rounded-full object-cover ring-1 ring-line', className)}
    />
  );
}
