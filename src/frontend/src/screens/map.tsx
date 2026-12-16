// The Architecture tab of the Design view.
//
// The owner decided on 2026-12-15 that Architecture is built into Studio and opens on demand.
// The page itself is in ./architecture/page. This file keeps the two names that the Design view imports.
import { architectureOffered } from '../server/architecture';
import type { Project, State } from '../types';
import { ArchitecturePage } from './architecture/page';

/** True when the server answers Architecture, so that the Design view shows the tab. */
export const mapsOffered = architectureOffered;

/** The Architecture of the repository of a project, or of a repository's main checkout. */
export function MapTab({ s, project }: { s: State; project: Project }) {
  return <ArchitecturePage key={project.repo} s={s} project={project} />;
}
