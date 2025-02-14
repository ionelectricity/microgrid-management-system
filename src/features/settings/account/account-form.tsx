import { z } from 'zod'
// import { format } from 'date-fns'
import { useForm } from 'react-hook-form'
// import { CalendarIcon, CaretSortIcon, CheckIcon } from '@radix-ui/react-icons'
import { CaretSortIcon, CheckIcon } from '@radix-ui/react-icons'
import { zodResolver } from '@hookform/resolvers/zod'
import { cn } from '@/lib/utils'
import { toast } from '@/hooks/use-toast'
import { Button } from '@/components/ui/button'
// import { Calendar } from '@/components/ui/calendar'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'

const timezones = [
  { label: 'Pacific Time (PT)', value: 'America/Los_Angeles' },
  { label: 'Mountain Time (MT)', value: 'America/Denver' },
  { label: 'Central Time (CT)', value: 'America/Chicago' },
  { label: 'Eastern Time (ET)', value: 'America/New_York' },
  { label: 'Greenwich Mean Time (GMT)', value: 'Etc/GMT' },
  { label: 'Central European Time (CET)', value: 'Europe/Paris' },
  { label: 'Eastern European Time (EET)', value: 'Europe/Athens' },
  { label: 'Moscow Standard Time (MSK)', value: 'Europe/Moscow' },
  { label: 'China Standard Time (CST)', value: 'Asia/Shanghai' },
  { label: 'Japan Standard Time (JST)', value: 'Asia/Tokyo' },
  { label: 'Australian Eastern Time (AET)', value: 'Australia/Sydney' },
] as const;


const accountFormSchema = z.object({
  name: z
    .string()
    .min(2, {
      message: 'Name must be at least 2 characters.',
    })
    .max(30, {
      message: 'Name must not be longer than 30 characters.',
    }),
  // dob: z.date({
  //   required_error: 'A date of birth is required.',
  // }),
  timezone: z.string({
    required_error: 'Please select a timezone.',
  }),
})

type AccountFormValues = z.infer<typeof accountFormSchema>

// This can come from your database or API.
const defaultValues: Partial<AccountFormValues> = {
  name: '',
}

export function AccountForm() {
  const form = useForm<AccountFormValues>({
    resolver: zodResolver(accountFormSchema),
    defaultValues,
  })

  function onSubmit(data: AccountFormValues) {
    toast({
      title: 'You submitted the following values:',
      description: (
        <pre className='mt-2 w-[340px] rounded-md bg-slate-950 p-4'>
          <code className='text-white'>{JSON.stringify(data, null, 2)}</code>
        </pre>
      ),
    })
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)} className='space-y-8'>
        <FormField
          control={form.control}
          name='name'
          render={({ field }) => (
            <FormItem>
              <FormLabel>Name</FormLabel>
              <FormControl>
                <Input placeholder='Your name' {...field} />
              </FormControl>
              <FormDescription>
                This is the name that will be displayed on your profile and in
                emails.
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        {/*<FormField*/}
        {/*  control={form.control}*/}
        {/*  name='dob'*/}
        {/*  render={({ field }) => (*/}
        {/*    <FormItem className='flex flex-col'>*/}
        {/*      <FormLabel>Date of birth</FormLabel>*/}
        {/*      <Popover>*/}
        {/*        <PopoverTrigger asChild>*/}
        {/*          <FormControl>*/}
        {/*            <Button*/}
        {/*              variant={'outline'}*/}
        {/*              className={cn(*/}
        {/*                'w-[240px] pl-3 text-left font-normal',*/}
        {/*                !field.value && 'text-muted-foreground'*/}
        {/*              )}*/}
        {/*            >*/}
        {/*              {field.value ? (*/}
        {/*                format(field.value, 'MMM d, yyyy')*/}
        {/*              ) : (*/}
        {/*                <span>Pick a date</span>*/}
        {/*              )}*/}
        {/*              <CalendarIcon className='ml-auto h-4 w-4 opacity-50' />*/}
        {/*            </Button>*/}
        {/*          </FormControl>*/}
        {/*        </PopoverTrigger>*/}
        {/*        <PopoverContent className='w-auto p-0' align='start'>*/}
        {/*          <Calendar*/}
        {/*            mode='single'*/}
        {/*            selected={field.value}*/}
        {/*            onSelect={field.onChange}*/}
        {/*            disabled={(date: Date) =>*/}
        {/*              date > new Date() || date < new Date('1900-01-01')*/}
        {/*            }*/}
        {/*          />*/}
        {/*        </PopoverContent>*/}
        {/*      </Popover>*/}
        {/*      <FormDescription>*/}
        {/*        Your date of birth is used to calculate your age.*/}
        {/*      </FormDescription>*/}
        {/*      <FormMessage />*/}
        {/*    </FormItem>*/}
        {/*  )}*/}
        {/*/>*/}
        <FormField
          control={form.control}
          name='timezone'
          render={({ field }) => (
            <FormItem className='flex flex-col'>
              <FormLabel>Timezone</FormLabel>
              <Popover>
                <PopoverTrigger asChild>
                  <FormControl>
                    <Button
                      variant='outline'
                      role='combobox'
                      className={cn(
                        'w-[300px] justify-between',
                        !field.value && 'text-muted-foreground'
                      )}
                    >
                      {field.value
                        ? timezones.find(
                            (timezone) => timezone.value === field.value
                          )?.label
                        : 'Select timezone'}
                      <CaretSortIcon className='ml-2 h-4 w-4 shrink-0 opacity-50' />
                    </Button>
                  </FormControl>
                </PopoverTrigger>
                <PopoverContent className='w-[300px] p-0'>
                  <Command>
                    <CommandInput placeholder='Search timezone...' />
                    <CommandEmpty>No timezone found.</CommandEmpty>
                    <CommandGroup>
                      <CommandList>
                        {timezones.map((timezone) => (
                          <CommandItem
                            value={timezone.label}
                            key={timezone.value}
                            onSelect={() => {
                              form.setValue('timezone', timezone.value)
                            }}
                          >
                            <CheckIcon
                              className={cn(
                                'mr-2 h-4 w-4',
                                timezone.value === field.value
                                  ? 'opacity-100'
                                  : 'opacity-0'
                              )}
                            />
                            {timezone.label}
                          </CommandItem>
                        ))}
                      </CommandList>
                    </CommandGroup>
                  </Command>
                </PopoverContent>
              </Popover>
              <FormDescription>
                This is the timezone that will be used in the dashboard.
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <Button type='submit'>Update account</Button>
      </form>
    </Form>
  )
}
