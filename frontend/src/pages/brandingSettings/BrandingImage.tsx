import * as React from 'react';
import { Brand } from '@patternfly/react-core';

/** Masthead logo area allows up to 189 x 36 px; icon graphics use a 16 px footprint. */
const LOGO_BOX = { maxWidth: '189px', maxHeight: '36px' };
const ICON_BOX = { maxWidth: '16px', maxHeight: '16px' };

type BrandingImageProps = {
  src: string;
  alt: string;
  variant?: 'logo' | 'icon';
  onNaturalSize?: (width: number, height: number) => void;
  testId?: string;
};

/**
 * Displays brand artwork within fixed bounds while preserving proportions. PatternFly does not
 * expose image max dimensions in utilities, so bounds come from inline styles on the slot.
 */
const BrandingImage: React.FC<BrandingImageProps> = ({
  src,
  alt,
  variant = 'logo',
  onNaturalSize,
  testId,
}) => (
  <Brand
    src={src}
    alt={alt}
    style={variant === 'logo' ? LOGO_BOX : ICON_BOX}
    data-testid={testId}
    onLoad={(e) => onNaturalSize?.(e.currentTarget.naturalWidth, e.currentTarget.naturalHeight)}
  />
);

export default BrandingImage;
