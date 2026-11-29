import { Rich } from '../../src/ui';

<Rich mode="active" text="A fixture reference." pid="fixture-project" onCommand={() => {}} />;
<Rich mode="inert" text="A fixture reference." />;

// @ts-expect-error The caller must choose how to handle references and actions.
<Rich text="A fixture reference." />;

// @ts-expect-error Inert text cannot use a project to open a reference.
<Rich mode="inert" text="A fixture reference." pid="fixture-project" />;

// @ts-expect-error Inert text cannot offer a terminal action.
<Rich mode="inert" text="A fixture command." onCommand={() => {}} />;
