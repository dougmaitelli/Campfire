// A classic script in the file:// trailer and a CommonJS import in the Node tools.
const output = "out";
const footage = `${output}/footage`;
function shot(id, bar, caption) {
  return { id, bar, caption, clip: `${footage}/${id}.webm` };
}

const storyboard = {
  output,
  footage,
  width: 1920,
  height: 1080,
  fps: 30,
  bpm: 124,
  chapters: [
    { id: "intro", bar: 0, caption: "Game night\nstarts here." },
    shot("ember", 2, "Pick Minecraft from the catalog"),
    shot("create", 5, "Create Lantern Grove"),
    shot("install", 9, "Install and start the server"),
    shot("console", 12, "Send a console command"),
    shot("game", 14, "See who's playing and who joined"),
    shot("plugin", 16, "Install the optional Game Club plugin"),
    shot("club", 19, "Invite players with the optional Game Club plugin"),
    shot("discord", 22, "Preview the live Discord card"),
    shot("files", 24, "Edit a server file"),
    shot("schedule", 26, "Schedule a nightly backup"),
    shot("mcp", 28, "Connect your AI agent with MCP"),
    shot("status", 30, "Copy the join address from the status page"),
    { id: "end", bar: 33, caption: "Try it in\n2 minutes." },
  ],
  cuts: {
    default: { entry: "index.html", duration: 68 },
    "ember-crackle": {
      entry: "ember-crackle.html",
      duration: 60,
      // Seconds from the start of the untrimmed recording.
      cues: {
        intro: 0,
        ember: 3.09,
        create: 8.03,
        install: 14.64,
        console: 20.61,
        game: 23.9,
        plugin: 28.02,
        club: 33.38,
        discord: 37.92,
        files: 41.33,
        schedule: 44.51,
        mcp: 47.81,
        status: 51.1,
        end: 56.04,
      },
    },
  },
  timeline(cut) {
    const { chapters, cuts, bpm, fps } = this;
    if (!Object.hasOwn(cuts, cut)) throw Error(`Unknown cut: ${cut}`);
    const { duration, cues } = cuts[cut];
    if (
      !Number.isInteger(fps) ||
      fps <= 0 ||
      !Number.isFinite(bpm) ||
      bpm <= 0 ||
      !Number.isFinite(duration) ||
      duration <= 0
    )
      throw Error("Invalid storyboard timing");
    if (
      chapters.length < 3 ||
      chapters[0].id !== "intro" ||
      chapters.at(-1).id !== "end"
    )
      throw Error("Expected intro, footage and end card");
    const ids = new Set();
    let previous = -1;
    const timeline = chapters.map((chapter, i) => {
      const { id, bar, clip, caption } = chapter;
      if (
        typeof id !== "string" ||
        !/^[a-z][a-z0-9-]*$/.test(id) ||
        ids.has(id)
      )
        throw Error(`Invalid or duplicate chapter: ${id}`);
      ids.add(id);
      if (typeof caption !== "string" || !caption.trim())
        throw Error(`Missing caption: ${id}`);
      const card = i === 0 || i === chapters.length - 1;
      if (card ? clip !== undefined : clip !== `${footage}/${id}.webm`)
        throw Error(`Invalid clip: ${id}`);
      const cue = cues ? cues[id] : bar;
      if (!Number.isFinite(cue) || cue < 0)
        throw Error(`Invalid ${cut} cue: ${id}`);
      const at = cues ? Math.round(cue * fps) / fps : (bar * 240) / bpm;
      if (!(at > previous && at < duration) || (i === 0 && at !== 0))
        throw Error(`Out-of-sequence ${cut} cue: ${id}`);
      previous = at;
      return { ...chapter, at };
    });
    if (cues) {
      for (const id of Object.keys(cues))
        if (!ids.has(id)) throw Error(`Extra ${cut} cue: ${id}`);
    }
    return timeline;
  },
};
if (typeof module !== "undefined") module.exports = storyboard;
