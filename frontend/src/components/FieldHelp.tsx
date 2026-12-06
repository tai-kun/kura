import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/react/popover";
import { HelpCircleIcon } from "./Icons";

interface FieldHelpProps {
  title: string;
  body: string;
  example?: string;
  buttonLabel: string;
  tone?: "default" | "error";
}

export function FieldHelp({ title, body, example, buttonLabel, tone = "default" }: FieldHelpProps) {
  return (
    <Popover>
      <PopoverTrigger
        className={tone === "error" ? "help-trigger help-trigger-error" : "help-trigger"}
        aria-label={buttonLabel}
      >
        <HelpCircleIcon size={16} />
      </PopoverTrigger>
      <PopoverContent
        className="help-popover"
        side="bottom"
        align="start"
        sideOffset={6}
        collisionPadding={16}
      >
        <PopoverTitle>{title}</PopoverTitle>
        <p className="help-body">{body}</p>
        {example && <div className="help-example">{example}</div>}
      </PopoverContent>
    </Popover>
  );
}
