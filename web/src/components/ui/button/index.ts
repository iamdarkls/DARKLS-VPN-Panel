// shadcn-vue Button variants mapped to the panel's shared control colors.
import { cva, type VariantProps } from 'class-variance-authority';
export { default as Button } from './Button.vue';
export const buttonVariants = cva(
  'inline-flex items-center justify-center gap-2 font-medium transition-colors disabled:pointer-events-none disabled:opacity-50',
  {
    variants: {
      variant: {
        default: 'primary',
        outline: 'secondary',
        ghost: 'ghost',
        danger: 'danger',
        'link-button': 'link-button',
      },
      size: { default: 'min-h-10', icon: 'size-10 shrink-0' },
    },
    defaultVariants: { variant: 'outline', size: 'default' },
  }
);
export type ButtonVariants = VariantProps<typeof buttonVariants>;
