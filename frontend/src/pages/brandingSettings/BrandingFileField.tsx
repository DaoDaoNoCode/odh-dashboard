import * as React from 'react';
import {
  Alert,
  Card,
  CardBody,
  FileUpload,
  Flex,
  FlexItem,
  FormGroup,
  FormHelperText,
  HelperText,
  HelperTextItem,
} from '@patternfly/react-core';
import { BRANDING_DARK_LOGO_FALLBACK, BRANDING_SLOT_INFO } from './const';
import { BrandingFile, BrandingSlot } from './types';
import { isWideLogo } from './utils';
import BrandingImage from './BrandingImage';
import { getBrandingBackingClassName } from './brandingBacking';

type BrandingFileFieldProps = {
  slot: BrandingSlot;
  /** Once saved, the slot displays this image URL. */
  url?: string;
  newFile?: File;
  storedFile?: BrandingFile;
  isRemoved: boolean;
  error?: string;
  /**
   * For an empty dark logo slot: the URL of the light logo that dark theme uses instead. The field
   * shows it on the dark backing with a note.
   */
  fallbackUrl?: string;
  helperText: string;
  isDisabled: boolean;
  onSelect: (file: File) => void;
  onClear: () => void;
};

const BrandingFileField: React.FC<BrandingFileFieldProps> = ({
  slot,
  url,
  newFile,
  storedFile,
  isRemoved,
  error,
  fallbackUrl,
  helperText,
  isDisabled,
  onSelect,
  onClear,
}) => {
  const { label, isLogo } = BRANDING_SLOT_INFO[slot];
  const [wideUrl, setWideUrl] = React.useState<string>();
  const uploadRef = React.useRef<HTMLDivElement>(null);
  const filename = newFile?.name ?? (storedFile && !isRemoved ? storedFile.key : '');
  const fieldId = `branding-${slot}`;
  const lightSlot = BRANDING_DARK_LOGO_FALLBACK[slot];
  // A refused file still gets a blob URL; show the error alone rather than the refused image.
  const currentUrl = error ? undefined : url;
  const fallbackLabel = lightSlot && !url && fallbackUrl ? BRANDING_SLOT_INFO[lightSlot].label : '';

  // FileUpload takes only text for its buttons, so the slot goes into their accessible names here;
  // six fields would otherwise each have buttons named just "Upload" and "Remove".
  React.useEffect(() => {
    const names: Record<string, string> = {
      Upload: `Upload ${label.toLowerCase()}`,
      Remove: `Remove ${label.toLowerCase()}`,
    };
    uploadRef.current?.querySelectorAll('button').forEach((button) => {
      const name = names[button.textContent.trim()];
      if (name) {
        button.setAttribute('aria-label', name);
      }
    });
  });

  return (
    // The label points at the file name box, the field's focusable element (no text area is shown).
    <FormGroup label={label} fieldId={`${fieldId}-filename`} data-testid={`branding-file-${slot}`}>
      {/* A Stack would take the full height of the group control and push the helper text below
          the group's box, onto the next field; a column Flex sizes to its content. */}
      <Flex direction={{ default: 'column' }} gap={{ default: 'gapMd' }}>
        <FlexItem>
          <div ref={uploadRef}>
            <FileUpload
              id={fieldId}
              filename={filename}
              filenameAriaLabel={filename ? `${label}: ${filename}` : `${label}: no file`}
              filenamePlaceholder="Drag and drop a file or upload one"
              browseButtonText="Upload"
              clearButtonText="Remove"
              hideDefaultPreview
              isDisabled={isDisabled}
              onFileInputChange={(_e, file) => onSelect(file)}
              onClearClick={() => onClear()}
              validated={error ? 'error' : 'default'}
            />
          </div>
        </FlexItem>
        {currentUrl || fallbackLabel ? (
          <FlexItem>
            <Card
              isCompact
              className={getBrandingBackingClassName(lightSlot ? 'dark' : 'light')}
              data-testid={`branding-current-backing-${slot}`}
            >
              <CardBody>
                {currentUrl ? (
                  <BrandingImage
                    key={currentUrl}
                    src={currentUrl}
                    alt={`Current ${label.toLowerCase()}`}
                    variant={isLogo ? 'logo' : 'icon'}
                    testId={`branding-current-${slot}`}
                    onNaturalSize={(width, height) =>
                      setWideUrl(isLogo && isWideLogo(width, height) ? currentUrl : undefined)
                    }
                  />
                ) : fallbackUrl ? (
                  <BrandingImage
                    key={fallbackUrl}
                    src={fallbackUrl}
                    alt={`${fallbackLabel}, used in dark theme`}
                    testId={`branding-fallback-${slot}`}
                  />
                ) : null}
              </CardBody>
            </Card>
          </FlexItem>
        ) : null}
        {fallbackLabel ? (
          <FlexItem>
            <Alert
              variant="info"
              isInline
              isPlain
              title={`The ${fallbackLabel.toLowerCase()} is used in dark theme.`}
              data-testid={`branding-fallback-note-${slot}`}
            />
          </FlexItem>
        ) : null}
        {currentUrl && wideUrl === currentUrl ? (
          <FlexItem>
            <Alert
              variant="warning"
              isInline
              isPlain
              title="Wide logos are scaled down to fit the masthead."
              data-testid={`branding-wide-warning-${slot}`}
            />
          </FlexItem>
        ) : null}
      </Flex>
      <FormHelperText>
        <HelperText>
          <HelperTextItem
            variant={error ? 'error' : 'default'}
            data-testid={error ? `branding-error-${slot}` : undefined}
          >
            {error ?? helperText}
          </HelperTextItem>
        </HelperText>
      </FormHelperText>
    </FormGroup>
  );
};

export default BrandingFileField;
