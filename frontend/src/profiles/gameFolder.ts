const FOLDER_PIN = 'dir:'

/** The folder a profile's install pin names, or '' when it runs the selected install. */
export const gameFolderOf = (install: string) =>
  install.startsWith(FOLDER_PIN) ? install.slice(FOLDER_PIN.length) : ''
