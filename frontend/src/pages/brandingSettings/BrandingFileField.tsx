import * as React from 'react';
import {
  Alert,
  Card,
  CardBody,
  FileUpload,
  FormGroup,
  FormHelperText,
  HelperText,
  HelperTextItem,
  Stack,
  StackItem,
} from '@patternfly/react-core';
import { BRANDING_SLOT_INFO } from './const';
import { BrandingFile, BrandingSlot } from './types';
import { isWideLogo } from './utils';
import BrandingImage from './BrandingImage';
import { getBrandingBackingClassName } from './BrandingPreview';

const DARK_SLOTS: BrandingSlot[] = ['logoDark', 'portalLogoDark'];

type BrandingFileFieldProps = {
  slot: BrandingSlot;
  /** Once saved, the slot displays this image URL. */
  url?: string;
  newFile?: File;
  storedFile?: BrandingFile;
  isRemoved: boolean;
  error?: string;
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
  helperText,
  isDisabled,
  onSelect,
  onClear,
}) => {
  const { label, isLogo } = BRANDING_SLOT_INFO[slot];
  const [wideUrl, setWideUrl] = React.useState<string>();
  const filename = newFile?.name ?? (storedFile && !isRemoved ? storedFile.key : '');
  const fieldId = `branding-${slot}`;

  return (
    <FormGroup label={label} fieldId={fieldId} data-testid={`branding-file-${slot}`}>
      <Stack hasGutter>
        <StackItem>
          <FileUpload
            id={fieldId}
            filename={filename}
            filenamePlaceholder="Drag and drop a file or upload one"
            browseButtonText="Upload"
            clearButtonText="Remove"
            hideDefaultPreview
            isDisabled={isDisabled}
            onFileInputChange={(_e, file) => onSelect(file)}
            onClearClick={() => onClear()}
            validated={error ? 'error' : 'default'}
          />
        </StackItem>
        {url ? (
          <StackItem>
            <Card
              isCompact
              className={getBrandingBackingClassName(DARK_SLOTS.includes(slot) ? 'dark' : 'light')}
              data-testid={`branding-current-backing-${slot}`}
            >
              <CardBody>
                <BrandingImage
                  key={url}
                  src={url}
                  alt={`Current ${label.toLowerCase()}`}
                  variant={isLogo ? 'logo' : 'icon'}
                  testId={`branding-current-${slot}`}
                  onNaturalSize={(width, height) =>
                    setWideUrl(isLogo && isWideLogo(width, height) ? url : undefined)
                  }
                />
              </CardBody>
            </Card>
          </StackItem>
        ) : null}
        {url && wideUrl === url ? (
          <StackItem>
            <Alert
              variant="warning"
              isInline
              isPlain
              title="Wide logos are scaled down to fit the masthead."
              data-testid={`branding-wide-warning-${slot}`}
            />
          </StackItem>
        ) : null}
      </Stack>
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
