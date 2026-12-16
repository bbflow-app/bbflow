import { render } from 'preact';
import type { InputDescriptor, InputValues } from './protocol.js';

// InputFields shows a text field for each launch input of a plugin, in a draft or in the
// tool options dialog. Each input needs a value before a start, and the server checks this
// again. A value has the rules of a model name, so the fields keep the length limit.
export class InputFields {
  private inputs: InputDescriptor[] = [];
  private fields: HTMLInputElement[] = [];
  private off = false;

  constructor(private readonly box: HTMLElement, private readonly prefix: string, private readonly changed: () => void) {}

  // set shows the fields of the inputs, with the values that they have. Only an own
  // property of values is a value, so that an input ID such as "constructor" gets no
  // value of Object.
  set(inputs: readonly InputDescriptor[] | undefined, values?: InputValues): void {
    this.inputs = [...(inputs ?? [])];
    render(<>{this.inputs.map(input =>
      <label key={input.id}><span>{input.label} <small aria-hidden="true">Required</small></span>
        <input id={`${this.prefix}-input-${input.id}`} type="text" maxLength={200} spellcheck={false}
          autoComplete="off" required disabled={this.off}
          value={values && Object.hasOwn(values, input.id) ? values[input.id] ?? '' : ''}
          onInput={() => this.changed()} />
      </label>
    )}</>, this.box);
    this.fields = [...this.box.querySelectorAll('input')];
    this.box.hidden = this.inputs.length === 0;
  }

  // The values without the spaces at the ends. An empty field has no value.
  get values(): InputValues {
    const values: InputValues = {};
    this.inputs.forEach((input, i) => {
      const value = this.fields[i]!.value.trim();
      if (value) values[input.id] = value;
    });
    return values;
  }

  // True when an input has no value, so that a start cannot happen yet.
  get missing(): boolean {
    return !!this.firstMissing;
  }

  get firstMissing(): { field: HTMLInputElement; label: string } | undefined {
    const index = this.fields.findIndex(field => !field.value.trim());
    return index < 0 ? undefined : { field: this.fields[index]!, label: this.inputs[index]!.label };
  }

  // Match plugin.ValidInputValue while the server checks the command preview.
  get invalid(): boolean {
    return this.fields.some(field => {
      const value = field.value.trim();
      return value !== '' && !/^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,199}$/.test(value);
    });
  }

  // The values as one text. A dialog compares it to tell an edit.
  get value(): string { return JSON.stringify(this.values); }

  set disabled(off: boolean) {
    this.off = off;
    for (const field of this.fields) field.disabled = off;
  }
}
