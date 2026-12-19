/** Whether a reply's model names piko as what answered: "piko", or
 *  "piko · " and the model. Chats from before the rename have "pw code" in
 *  its place (server-go conversations, PikoReply). */
export const pikoReply = (model: string | null | undefined): boolean => /^(?:piko(?: · |$)|pw code)/.test(model ?? '')
