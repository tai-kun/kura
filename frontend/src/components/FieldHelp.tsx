import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/solid/popover";
import { Show } from "solid-js";
import { HelpCircleIcon } from "./Icons";

interface FieldHelpProps {
  title: string;
  body: string;
  example?: string;
  buttonLabel: string;
  tone?: "default" | "error";
}

export function FieldHelp(props: FieldHelpProps) {
  return (
    <Popover>
      <PopoverTrigger
        class={props.tone === "error" ? "help-trigger help-trigger-error" : "help-trigger"}
        aria-label={props.buttonLabel}
      >
        <HelpCircleIcon size={16} />
      </PopoverTrigger>
      <PopoverContent
        class="help-popover"
        side="bottom"
        align="start"
        sideOffset={6}
        collisionPadding={16}
      >
        <PopoverTitle>{props.title}</PopoverTitle>
        <p class="help-body">{props.body}</p>
        <Show when={props.example}>{(example) => <div class="help-example">{example()}</div>}</Show>
      </PopoverContent>
    </Popover>
  );
}
