export const THEME_KEY = "miniclimate-theme";

/**
 * Runs before the page paints (inlined in the layout), so a saved dark theme
 * never flashes light first. "system" leaves data-theme off and lets the
 * prefers-color-scheme rule in globals.css decide.
 */
export const themeScript = `try{var t=localStorage.getItem("${THEME_KEY}");if(t==="light"||t==="dark")document.documentElement.dataset.theme=t}catch(e){}`;
